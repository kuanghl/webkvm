package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"webkvm/internal/api"
	"webkvm/internal/audit"
	"webkvm/internal/auth"
	"webkvm/internal/backupstore"
	"webkvm/internal/compute"
	"webkvm/internal/compute/incus"
	"webkvm/internal/config"
	"webkvm/internal/configstore"
	"webkvm/internal/events"
	"webkvm/internal/ha"
	"webkvm/internal/hostsched"
	"webkvm/internal/incusremote"
	"webkvm/internal/libvirt"
	"webkvm/internal/libvirtbackup"
	"webkvm/internal/logging"
	"webkvm/internal/models"
	"webkvm/internal/netguard"
	"webkvm/internal/nodes"
	"webkvm/internal/oidc"
	"webkvm/internal/smart"
	"webkvm/internal/tokens"
	"webkvm/internal/user"
	"webkvm/internal/vmsched"
	"webkvm/internal/webpush"
)

// Set by -ldflags at build time. Defaults are used for `go run`.
var (
	Version   = "dev"
	BuildTime = "unknown"
	Commit    = ""
)

// mustContainerVersion returns the container daemon version ("" on error)
func mustContainerVersion(b *incus.IncusBackend) string {
	v, err := b.ServerInfo()
	if err != nil {
		return ""
	}
	return v
}

func main() {
	if handled := handleEarlyFlags(); handled {
		return
	}

	// Set up structured logging early so even pre-config errors
	// (e.g. invalid .env) land in the right format. Defaults: json+info.
	logFormat := os.Getenv("WEBKVM_LOG_FORMAT")
	if logFormat == "" {
		logFormat = "json"
	}
	logLevel := os.Getenv("WEBKVM_LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}
	logging.Init(logFormat, logLevel)
	logger := slog.Default().With("component", "main")
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("config_load_failed", "err", err)
		os.Exit(1)
	}
	if cfg.DisableAppArmor && libvirt.AppArmorActive() {
		logger.Warn("apparmor_disabled_for_webkvm_domains",
			"reason", "libvirt marks external snapshot backing files read-only under AppArmor",
			"reenable_with", "WEBKVM_DISABLE_APPARMOR=0")
	}
	// Build-time -ldflags Version takes precedence; only fall back to the
	// env var if the binary was built without one.
	if Version != "dev" {
		cfg.Version = Version
	}
	if BuildTime != "unknown" {
		cfg.BuildTime = BuildTime
	}
	if Commit != "" {
		cfg.Commit = Commit
	}
	// If WEBKVM_LOG_FILE is set (typically via a systemd drop-in),
	// re-init logging so the same records are also written to that
	// file. This is the path /api/system/logs reads back. This has
	// to happen here and not before config.Load because config.Load()
	// reads .env as a fallback.
	if cfg.LogFile != "" {
		logging.InitWithFile(logFormat, logLevel, cfg.LogFile)
		logger = slog.Default().With(
			"component", "main",
			"version", cfg.Version,
			"build_time", cfg.BuildTime,
		)
		slog.SetDefault(logger)
		logger.Info("log_file_enabled", "path", cfg.LogFile)
	} else {
		// No file tee: enrich the default with version/build_time
		// the same way we would inside the if branch above.
		logger = slog.Default().With(
			"version", cfg.Version,
			"build_time", cfg.BuildTime,
		)
		slog.SetDefault(logger)
	}

	// Shutdown context for background goroutines (libvirt reconnection,
	// event loop, backup runner, metrics). Created early so it can be
	// wired into the libvirt retry loop before the event loop is set up.
	eventCtx, cancelEvents := context.WithCancel(context.Background())
	defer cancelEvents()

	// --- Settings store: MUST be initialized before anything that
	// reads from it. Phase 1.7-bis wired 12 of the 30+ schema fields
	// to live code paths, so the order below matters.
	//
	// server.incus_enabled needs special handling other restart-required
	// settings don't: unlike server.bind_addr (whose schema default
	// already matches config.Config's own default, so the two silently
	// agree until an operator picks a value in the UI), Incus has been
	// env-var-only until now. If we let a fresh install of THIS schema
	// seed the key with a fixed `false` default, an existing install
	// that has always run with WEBKVM_INCUS_ENABLED=true would lose its
	// containers the moment it upgrades — the settings store bakes its
	// default into config.json on first load, silently overriding the
	// env var from then on. Patching the schema's own Default from
	// cfg.IncusEnabled BEFORE the store is created means the store's
	// first-ever value for this key is whatever the env var already
	// said; only once an operator explicitly changes it in the UI does
	// the stored value (correctly) start overriding the env var.
	schema := configstore.DefaultSchema()
	for i := range schema.Fields {
		if schema.Fields[i].Key == "server.incus_enabled" {
			schema.Fields[i].Default = cfg.IncusEnabled
		}
	}
	settingsStore, err := configstore.New(cfg.DataDir, schema)
	if err != nil {
		logger.Error("configstore_init_failed", "err", err)
		os.Exit(1)
	}
	logger.Info("configstore_loaded", "path", settingsStore.Path(), "pending_restart", settingsStore.PendingRestart())

	// SEG-2: the audit log, request log and jail must resolve the client IP
	// exactly like the rate limiters (live settings, not env vars). Without
	// this, a proxied request is attributed to NPM's IP and never banned.
	logging.SetClientIPResolver(func(r *http.Request) (net.IP, bool) {
		return auth.ResolveClientIP(r, settingsStore)
	})

	// Apply server.bind_addr / server.port from the settings store. NOTE:
	// the store always answers (its schema defaults are 0.0.0.0 and 8080),
	// so these values WIN over the BIND_ADDR and PORT environment variables,
	// even on the very first start; the env vars only matter when the store
	// returns nothing. Change the address/port in Settings (or config.json),
	// not in the unit file. The override is logged below.
	bindAddr := cfg.BindAddr
	if v := settingsStore.GetString("server.bind_addr"); v != "" {
		bindAddr = v
	}
	port := cfg.Port
	if v := settingsStore.GetInt("server.port"); v > 0 {
		port = v
	}
	if bindAddr != cfg.BindAddr || port != cfg.Port {
		logAddrOverride := logger.Info
		if bindAddr != cfg.BindAddr {
			// config.json silently beats the BIND_ADDR env var of the unit;
			// make it visible, since an operator who sets BIND_ADDR=127.0.0.1
			// would otherwise be surprised by a LAN-facing listener.
			logAddrOverride = logger.Warn
		}
		logAddrOverride("settings_overrode_addr",
			"bind_addr_from", cfg.BindAddr, "bind_addr_to", bindAddr,
			"port_from", cfg.Port, "port_to", port,
			"msg", "server.bind_addr in config.json overrides the BIND_ADDR environment variable")
	}
	cfg.BindAddr = bindAddr
	cfg.Port = port
	if v := settingsStore.GetString("server.public_host"); v != "" {
		cfg.PublicHost = v
	}
	// The store's value is authoritative from here on (its Default was
	// already seeded from cfg.IncusEnabled above on first ever load, so
	// this is never a silent downgrade of an existing env-var setup).
	cfg.IncusEnabled = settingsStore.GetBool("server.incus_enabled")

	// TLS: serve HTTPS directly with a self-signed cert and/or automatic
	// Let's Encrypt. Wired from the same settings store as bind_addr/port
	// so the installer (or the Settings page) can persist it and the
	// backend picks it up on the next restart.
	tlsConfig, tlsMode := configureTLS(settingsStore, cfg.DataDir, logger)
	if tlsConfig == nil {
		allowInsecure := os.Getenv("WEBKVM_ALLOW_INSECURE_HTTP") == "1"
		if effective := effectiveBindAddr(cfg.BindAddr, false, allowInsecure); effective != cfg.BindAddr {
			logger.Error("insecure_listener_refused",
				"bind_addr", cfg.BindAddr,
				"fallback", effective,
				"msg", "refusing a plaintext listener on a non-loopback address; set WEBKVM_ALLOW_INSECURE_HTTP=1 to override in a lab")
			cfg.BindAddr = effective
		} else if !isLoopbackBind(cfg.BindAddr) {
			logger.Warn("insecure_listener",
				"bind_addr", cfg.BindAddr,
				"msg", "listening on a non-loopback address without TLS: passwords and session cookies travel in clear text; enable server.tls_cert/tls_key or put a TLS reverse proxy in front")
		}
	}

	// Also re-apply the log level from the store so the operator's
	// Settings page choice takes precedence over the env-var. The
	// env-var is just a first-boot default.
	if v := settingsStore.GetString("logging.level"); v != "" {
		logging.SetLevel(v)
	}
	if v := settingsStore.GetString("logging.format"); v != "" && cfg.LogFile == "" {
		logging.SetFormat(v)
	}

	lv := libvirt.NewConnector(cfg.LibvirtURI, cfg)

	libvirtStartDelay := cfg.LibvirtStartDelaySec
	if v := settingsStore.GetInt("server.libvirt_start_delay_sec"); v > 0 {
		libvirtStartDelay = v
	}

	if libvirtStartDelay > 0 {
		logger.Info("libvirt_startup_delay_enabled", "delay_sec", libvirtStartDelay)
		waitDeadline := time.Now().Add(time.Duration(libvirtStartDelay) * time.Second)
		for {
			if err := lv.Open(); err == nil {
				break
			}
			if time.Now().After(waitDeadline) {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	} else {
		_ = lv.Open()
	}

	if !lv.IsConnected() {
		logger.Warn("libvirt_connect_failed", "uri", cfg.LibvirtURI)
		logger.Warn("running_in_offline_mode", "note", "VM operations will fail until libvirt is available")
		// Retry in background with exponential backoff so the backend
		// recovers automatically when libvirtd becomes available.
		go retryLibvirtConnect(eventCtx, logger, lv, cfg)
	} else {
		logger.Info("libvirt_connected", "uri", cfg.LibvirtURI)
		defer lv.Close()
		if libvirtStartDelay > 0 {
			waitCtx, waitCancel := context.WithTimeout(eventCtx, time.Duration(libvirtStartDelay)*time.Second)
			_ = lv.WaitForPools(waitCtx, time.Duration(libvirtStartDelay)*time.Second)
			waitCancel()
		}
		lv.EnsureDefaults()
		// Sweep stale import leftovers (orphan .tmp uploads and OVA
		// work dirs) from previous runs. The normal import path
		// cleans up after itself via defer, but a crash or OOM kill
		// leaves files behind. Anything older than 1 hour is safe
		// to remove because a successful import finishes in
		// minutes and any retry would create a new temp file.
		stats, err := lv.CleanupStaleImports(1 * time.Hour)
		if err != nil {
			logger.Warn("stale_import_cleanup_failed", "err", err)
		} else if stats.TmpFiles > 0 || stats.OvaDirs > 0 {
			logger.Info("janitor_cleanup_done",
				"tmp_files", stats.TmpFiles,
				"ova_dirs", stats.OvaDirs,
				"bytes_freed", stats.BytesFree,
				"mb_freed", stats.BytesFree/1024/1024)
		}

		// CIFS and iSCSI CHAP secret mappings: hydrate the in-memory map from disk
		// and warn about any secret we know about that's no longer
		// in libvirt (e.g. after a libvirtd reinstall). Neither
		// step is fatal — operators can recover via the API.
		if err := libvirt.LoadCIFSSecrets(lv); err != nil {
			logger.Warn("cifs_secrets_load_failed", "err", err.Error())
		}
		if err := libvirt.VerifyCIFSSecretsConsistency(eventCtx, lv); err != nil {
			logger.Warn("cifs_secrets_inconsistent", "err", err.Error())
		}
		if err := libvirt.LoadCHAPSecrets(lv); err != nil {
			logger.Warn("chap_secrets_load_failed", "err", err.Error())
		}
		if err := libvirt.VerifyCHAPSecretsConsistency(eventCtx, lv); err != nil {
			logger.Warn("chap_secrets_inconsistent", "err", err.Error())
		}
	}

	// Auth manager with the settings store wired in. The store is
	// consulted on every GenerateToken (TTL) and every Middleware
	// invocation (allow_api_tokens), so a Settings page change takes
	// effect on the next request — no restart.
	authMgr := auth.NewManagerWithPath(cfg.JWTSecret, settingsStore, cfg.RevokedFile())

	// Cookie security: without TLS the Secure flag makes browsers drop the
	// session cookie on plain HTTP and logins bounce straight back to the
	// login page (GitHub issue #5) — see cookiesSecure.
	effectiveSecureCookies := cookiesSecure(cfg.SecureCookies, tlsMode, os.Getenv("WEBKVM_COOKIE_SECURE") != "")
	if !effectiveSecureCookies && cfg.SecureCookies {
		logger.Info("plain_http_cookies",
			"secure", false,
			"msg", "TLS is off; cookies written without the Secure flag so LAN HTTP login works (set WEBKVM_COOKIE_SECURE=true to force it back)")
	}
	authMgr.SetSecureCookies(effectiveSecureCookies)

	// V13-SEC-02: global per-IP rate limiter (token bucket + sweeper).
	// settingsStore implements auth.RateLimitSettings, so enabled/rps/
	// burst/trusted_cidrs reload live from the Settings page.
	globalRateLimiter := auth.NewGlobalRateLimiter(settingsStore)
	defer globalRateLimiter.Close()
	loginLimiter := auth.NewLoginRateLimiterWithSettings(settingsStore)
	// F-B: login counters live on the shared DRBD volume (DATADIR) so a
	// control-plane failover does not hand an attacker a clean slate.
	if err := loginLimiter.EnablePersistence(filepath.Join(cfg.DataDir, "ratelimit.json")); err != nil {
		logger.Warn("ratelimit_persistence_load_failed", "err", err)
	}

	// Created before the tokens store because the API-token validator
	// below reads the owner's live role and session epoch from it.
	userStore, err := user.NewStore(cfg.DataDir)
	if err != nil {
		logger.Error("user_store_init_failed", "err", err)
		os.Exit(1)
	}

	// API tokens: long-lived Bearer tokens for scripting. The store
	// is consulted by the auth middleware as a fallback after JWT
	// validation, so session cookies and API tokens share the same
	// Authorization header.
	tokensStore, err := tokens.New(cfg.DataDir)
	if err != nil {
		logger.Error("tokens_store_init_failed", "err", err)
		os.Exit(1)
	}
	authMgr.SetTokenValidator(func(plain string) (string, string, int, error) {
		t, err := tokensStore.Validate(plain)
		if err != nil {
			return "", "", 0, err
		}
		// The role is read live from the user store, not from the token:
		// a token minted while its owner was an admin must not keep admin
		// powers after a demotion. Falling back to the stored role keeps
		// tokens working if the account lookup fails for an unrelated
		// reason (SessionEnforcer rejects a truly missing account anyway).
		role := t.Role
		if u, uErr := userStore.Get(t.Username); uErr == nil {
			role = u.Role
		}
		return t.Username, role, t.SessionEpoch, nil
	})
	// Sweep expired tokens every hour. Best-effort.
	go func() {
		t := time.NewTicker(1 * time.Hour)
		defer t.Stop()
		for range t.C {
			func() {
				defer func() {
					if r := recover(); r != nil {
						logger.Error("tokens_purge_panicked", "recover", r)
					}
				}()
				if n, _ := tokensStore.PurgeExpired(); n > 0 {
					logger.Info("tokens_purged", "count", n)
				}
			}()
		}
	}()

	auditLogger, err := audit.New(cfg.AuditLogFile())
	if err != nil {
		logger.Error("audit_log_init_failed", "err", err)
		os.Exit(1)
	}
	// Durability contract: flush + fsync + close the audit
	// log on shutdown so the last acknowledged entries are never lost to
	// a buffered write.
	defer auditLogger.Close()

	// Job sweeper: purge finished ISO/appliance jobs older
	// than 24h on a 5-minute ticker. queued/running jobs are never
	// removed, regardless of age.
	api.StartJobSweeper(eventCtx, 5*time.Minute, 24*time.Hour, logger.Info)
	logger.Info("job_sweeper_started", "interval", "5m", "ttl", "24h")

	// Nodes registry: every libvirt host the backend knows about.
	// The local node is auto-created from cfg.LibvirtURI; remote
	// nodes are added via /api/nodes (admin only).
	nodesReg, err := nodes.New(cfg.DataDir, cfg.LibvirtURI)
	if err != nil {
		logger.Error("nodes_registry_init_failed", "err", err)
		os.Exit(1)
	}
	logger.Info("nodes_loaded", "path", nodesReg.Path(), "count", len(nodesReg.List()))

	// Managed cluster SSH key + pooled connections to remote libvirt nodes.
	// The URI-based federation wrappers (HostResources, ListRemoteDomains...)
	// use this pool once registered.
	sshKeyStore := nodes.SharedSSHKeyStore(cfg.DataDir)
	libvirtPool := libvirt.NewPool(api.ClusterSSHConnURI(sshKeyStore, func() nodes.Transport {
		return nodes.ParseTransport(settingsStore.GetString("cluster.libvirt_transport"))
	}))
	libvirt.SetDefaultPool(libvirtPool)
	defer libvirtPool.Close()

	serverBootTime := time.Now()
	nodesReg.SetLocalProber(func() (string, string, int64, int64, int64, string, error) {
		status := "online"
		lvStatus := "ok"
		if lv == nil || lv.Get() == nil {
			lvStatus = "down"
			status = "degraded"
		}
		var stat syscall.Statfs_t
		var free, total int64
		if err := syscall.Statfs(cfg.DataDir, &stat); err == nil {
			free = int64(stat.Bavail) * int64(stat.Bsize)
			total = int64(stat.Blocks) * int64(stat.Bsize)
		}
		uptime := int64(time.Since(serverBootTime).Seconds())
		return status, cfg.Version, uptime, free, total, lvStatus, nil
	})
	nodesReg.SetRemoteProber(func(uri string) (int, int64, int64, error) {
		cpus, free, total, err := libvirt.HostResources(uri)
		// Typed error so the registry can tell "SSH access not set up"
		// (no key, host key unpinned, key rejected) from a down host.
		return cpus, free, total, libvirt.ClassifyNodeError(err)
	})
	// This host's CPUs/RAM come from a local read (never the SSH pool, and
	// never the values a previous control-plane host persisted).
	nodesReg.SetLocalCapacityReader(nodes.ReadLocalCapacity)
	nodesReg.SetIncusProber(func(node nodes.Node) (string, error) {
		credentials, err := nodesReg.IncusCredentials().Load(node.CredentialID)
		if err != nil {
			return "", err
		}
		probeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		backend, err := incus.NewRemoteIncusBackend(probeCtx, node.URI, incusremote.Credentials{
			ClientCertificate: credentials.ClientCertificate,
			ClientKey:         credentials.ClientKey,
			ServerCertificate: credentials.ServerCertificate,
		}, node.Project)
		if err != nil {
			return "", err
		}
		defer backend.Close()
		return backend.ServerInfo()
	})
	go nodesReg.StartHealthMonitor(eventCtx, 30*time.Second)

	// Event hub for SSE broadcasts (VM state changes)
	hub := events.NewHub()

	// Start the libvirt event loop (with polling fallback) so the SSE
	// channel receives VM state changes in realtime.
	stopEventLoop := lv.StartEventLoop(eventCtx, hub, 4*time.Second)
	defer stopEventLoop()

	// Backup v2: multi-target / schedule / retention system.
	// The runner is wired with the same dataDir the rest of the
	// backend uses, so a backup of {DataDir} covers every file
	// the running server depends on (users.json, audit.log,
	// backup/, nodes.json, api-tokens.json, jwt.key, etc.).
	//
	// computeBackend is declared here (assigned once the KVM connector
	// and optional LXD backend are built below) so the runner's VMSource
	// / XML / snapshot / export closures see the FINAL combined backend:
	// containers from LXD are backed up via their native export stream.
	var computeBackend compute.Backend
	backupStore, err := backupstore.New(cfg.DataDir)
	if err != nil {
		logger.Error("backupstore_init_failed", "err", err)
		os.Exit(1)
	}
	backupRunner := backupstore.NewRunnerWithIncremental(
		backupStore,
		cfg.DataDir,
		func() backupstore.BackupConfig {
			return backupstore.BackupConfig{
				MaxFileSizeMB: settingsStore.GetInt("backup.max_file_size_mb"),
				VerifyOnWrite: settingsStore.GetBool("backup.verify_on_write"),
			}
		},
		// VMSource lets the runner honour per-target VMFilter
		// (all / include / exclude) and per-target VMIDs at
		// backup time. A failure here aborts the run rather
		// than silently writing an empty archive. The combined
		// backend merges KVM VMs and LXD containers (v1.4).
		func() ([]models.VM, error) { return computeBackend.ListDomains() },
		// VMXMLSource returns the libvirt <domain> XML for
		// each in-scope VM, used to populate domain.xml in
		// the per-VM archive. Without this the per-VM tars
		// would be missing the XML and a restore would be
		// incomplete. main.go is the only production caller;
		// tests can pass nil.
		func(id string) (string, error) { return computeBackend.GetDomainXML(id) },
		// VMSnapshotSource returns snapshot metadata and
		// overlay volumes for each in-scope VM, used to
		// populate the snapshots/ entries in the per-VM
		// archive. Optional; nil skips snapshot data.
		func(id string) ([]backupstore.SnapshotBackup, error) {
			return computeBackend.ExportSnapshots(id)
		},
		// VMExportSource streams the native LXD export for
		// containers straight into the per-VM archive
		// (io.Copy from /1.0/instances/<name>/export — no
		// double buffering). KVM VMs never take this path.
		func(ctx context.Context, vm models.VM, w io.Writer) (int64, error) {
			if vm.Hypervisor != "incus" {
				return 0, fmt.Errorf("instance %q is not an LXD container", vm.ID)
			}
			res, xerr := computeBackend.ExportDomain(ctx, vm.ID, compute.ExportBackupOptions{Compress: "gzip"}, w)
			return res.TotalBytes, xerr
		},
		// VMBeginBackup starts a push-mode libvirt backup
		// (incremental). Wired to libvirtbackup.BeginBackup.
		libvirtbackup.BeginBackup,
		// VMListCheckpoints returns checkpoint names for a domain.
		libvirtbackup.ListCheckpoints,
		// VMDeleteCheckpoint removes a checkpoint and its bitmap.
		libvirtbackup.DeleteCheckpoint,
		logger,
	)
	go backupRunner.Start(eventCtx)
	logger.Info("backupstore_loaded", "targets", len(backupStore.ListTargets()), "schedules", len(backupStore.ListSchedules()))
	// V13-BCK-03: retention janitor — a dedicated 6h goroutine, decoupled
	// from the cron ticker that fires backup jobs. A failing target is
	// logged and skipped; it never aborts the cycle.
	backupstore.StartRetentionJanitor(eventCtx, 6*time.Hour, backupStore, logger)
	logger.Info("retention_janitor_started", "interval", "6h")

	// Metrics collector: 5s sampling, in-memory ring buffer per VM.
	// Telemetry, history, alerts and notification channels.
	obs := wireObservability(observabilityDeps{
		cfg:         cfg,
		hub:         hub,
		eventCtx:    eventCtx,
		logger:      logger,
		lv:          lv,
		backupStore: backupStore,
	})
	metrics := obs.metrics
	hostMetrics := obs.hostMetrics
	metricHist := obs.metricHist
	alerter := obs.alerter
	notifier := obs.notifier

	// Firewall: per-VM rules, host ruleset with Safe-Apply, bridge kinds.
	fw := wireFirewall(firewallDeps{
		cfg:      cfg,
		settings: settingsStore,
		logger:   logger,
		lv:       lv,
	})
	fwStore := fw.store
	fwMgr := fw.manager

	// V1.4-Fase 0: the ComputeBackend seam. KVM is the only backend; the
	// adapter wraps the existing connector so api handlers never touch
	// libvirt types. Bind the managed-bridge/network predicates too.
	computeBackend = compute.NewKVMBackend(lv)
	compute.BindHelpers(libvirt.IsManagedBridge, libvirt.IsManagedNetwork)
	compute.BindInferPoolPurpose(libvirt.InferPoolPurpose)

	// V1.4-Fase 1: optional LXD container backend. Fail-safe: when
	// disabled or when the daemon socket is unreachable, the backend
	// degrades to KVM-only with zero regression.
	// v2.4: the backend uses ONE network model — real OS-level Linux
	// bridges (vmbr0, vmbr1, …). No libvirt network-name resolver is
	// needed: the network IS the bridge. A per-container metrics collector
	// shares the KVM sink.
	var incusMetrics *incus.MetricsCollector
	if cfg.IncusEnabled {
		incusSocket := cfg.IncusSocket
		if incusBackend, lerr := incus.NewIncusBackend(incusSocket, incus.WithAllowedProfiles(func() []string {
			return settingsStore.GetList("incus.allowed_profiles")
		})); lerr != nil {
			logger.Warn("incus_disabled", "err", lerr, "socket", incusSocket)
		} else {
			computeBackend = compute.NewCombined(computeBackend, incusBackend)
			logger.Info("incus_connected", "socket", incusSocket, "server_version", mustContainerVersion(incusBackend))
			// Container metrics feed the same history store + alert
			// engine as KVM, so charts and alerts just work for LXC.
			incusMetrics = incusBackend.NewMetricsCollector(hub)
			go incusMetrics.Run(eventCtx)
			incusMetrics.SetSink(func(vmID string, at time.Time, m models.VMMetrics) {
				metricHist.Record(vmID, at, m)
				alerter.Evaluate(vmID, at, m)
			})
			// Ensure dedicated Incus container pool exists.
			if err := incusBackend.EnsureIncusPool(context.Background(), cfg); err != nil {
				logger.Warn("incus_pool_ensure_failed", "err", err)
			}
		}
	}

	// VM power scheduler: automatic start/stop via cron and automatic
	// snapshot retention. Operates through computeBackend so both KVM VMs
	// and Incus containers benefit identically.
	vmSchedStore := vmsched.NewStore(cfg.DataDir)
	if serr := vmSchedStore.Load(); serr != nil {
		logger.Warn("vmsched_load_failed", "err", serr)
	}
	// Node-scoped schedules: the local node's VMs run on the local
	// compute backend; a remote node's schedule resolves through the
	// libvirt pool (see schedCompute). Legacy bare keys are re-keyed to
	// the local node.
	var localNodeID string
	for _, n := range nodesReg.List() {
		if n.IsLocal() {
			localNodeID = n.ID
		}
	}
	vmSchedStore.MigrateLegacy(localNodeID)
	schedCompute := func(nodeID string) (compute.Backend, error) {
		if nodeID == localNodeID || nodeID == "" {
			if computeBackend == nil {
				return nil, fmt.Errorf("compute backend not connected")
			}
			return computeBackend, nil
		}
		node, ok := nodesReg.Get(nodeID)
		if !ok || !node.Enabled {
			return nil, fmt.Errorf("scheduled node %q is not registered or disabled", nodeID)
		}
		if node.Driver() != nodes.BackendLibvirt {
			return nil, fmt.Errorf("scheduled actions are only supported for libvirt nodes, not %q", nodeID)
		}
		conn, err := libvirtPool.Connector(context.Background(), node)
		if err != nil {
			return nil, err
		}
		return compute.NewKVMBackend(conn), nil
	}
	vmScheduler := vmsched.NewScheduler(vmSchedStore, func(nodeID, vmID, action string) error {
		be, err := schedCompute(nodeID)
		if err != nil {
			return err
		}
		switch action {
		case "start":
			return be.StartDomain(vmID)
		case "stop":
			return be.ShutdownDomain(vmID)
		}
		return fmt.Errorf("unknown action %q", action)
	}, func(nodeID, vmID string, maxKeep int) error {
		be, err := schedCompute(nodeID)
		if err != nil {
			return err
		}
		snapName := "auto-" + time.Now().Format("20060102-150405")
		_, err = be.CreateSnapshot(vmID, models.CreateSnapshotRequest{
			Name:        snapName,
			Description: "Automated snapshot by scheduler",
		})
		if err != nil {
			return err
		}
		if maxKeep > 0 {
			snaps, err := be.ListSnapshots(vmID)
			if err == nil {
				var autoSnaps []models.Snapshot
				for _, s := range snaps {
					if strings.HasPrefix(s.Name, "auto-") {
						autoSnaps = append(autoSnaps, s)
					}
				}
				sort.Slice(autoSnaps, func(i, j int) bool {
					return autoSnaps[i].CreationTime < autoSnaps[j].CreationTime
				})
				if len(autoSnaps) > maxKeep {
					toDelete := len(autoSnaps) - maxKeep
					for i := 0; i < toDelete; i++ {
						targetID := autoSnaps[i].ID
						if targetID == "" {
							targetID = autoSnaps[i].Name
						}
						_, _ = be.DeleteSnapshot(vmID, targetID)
					}
				}
			}
		}
		return nil
	}, logger)
	vmScheduler.Start()
	logger.Info("vmsched_ready")

	// Host package-update scheduler: automatic upgrades via cron. The run
	// callback is wired in NewRouter once the Handler exists.
	hostSchedStore := hostsched.NewStore(cfg.DataDir)
	if herr := hostSchedStore.Load(); herr != nil {
		logger.Warn("hostsched_load_failed", "err", herr)
	}
	hostScheduler := hostsched.NewScheduler(hostSchedStore, nil, logger)
	hostScheduler.Start()
	logger.Info("hostsched_ready")

	jail, err := netguard.New(cfg.DataDir, logger)
	if err != nil {
		logger.Warn("jail_init_failed", "err", err)
	}
	// The ban list came from the shared volume; the nft set is node-local,
	// so this node must rebuild it after a failover.
	if err == nil && jail != nil {
		// Every firewall Apply recreates `ip webkvm`, so the renderer must
		// re-emit the live bans or the jail_blacklist set would come back
		// empty while the jail still lists those IPs as banned.
		fwMgr.SetJailBans(jail.ActiveBans)
		if n := jail.ReapplyBans(); n > 0 {
			logger.Info("jail_bans_restored", "count", n)
		}
	}
	if notifier != nil {
		jail.SetAlertFunc(func(level, subject, msg string) {
			notifier.Record(level, subject, msg)
		})
	}
	// Background feed of the HA fencing evidence ledger (only probes while
	// modules.cluster_ha is on).
	(&ha.FencingCollector{DataDir: cfg.DataDir, Logger: logger,
		Enabled: func() bool { return settingsStore.GetBool("modules.cluster_ha") }}).Start(eventCtx)

	go jail.Janitor(eventCtx)
	go jail.StartSSHWatcher(eventCtx)

	// S.M.A.R.T. background health watcher
	var smartAlertFn smart.AlertFunc
	if notifier != nil {
		smartAlertFn = func(level, subject, msg string) {
			notifier.Record(level, subject, msg)
		}
	}
	smartWatcher := smart.NewWatcher(24*time.Hour, smartAlertFn, logger)
	smartWatcher.Start(eventCtx)

	// Backup completion → notification channels (success/failure).
	if notifier != nil {
		backupRunner.SetAlertFunc(func(level, subject, msg string) {
			notifier.Record(level, subject, msg)
		})
	}
	// Backup/restore progress → SSE, so the task drawer and the Backup page
	// stop polling /api/backup/jobs while a job runs.
	backupStore.SetJobObserver(func(j backupstore.Job) {
		hub.Broadcast(events.Event{
			Type:      "backup.job",
			Timestamp: time.Now().Unix(),
			Data:      j,
		})
	})

	if oc, err := oidc.FromEnv(); err != nil {
		logger.Warn("oidc_config_invalid", "err", err)
	} else if oc.Enabled {
		// Discovery talks to the IdP over the network. Bound it so a
		// blackholed or slow issuer cannot hold the listener back: 10 s
		// covers the two serial GETs (issuer + configuration) with
		// headroom, and on failure SSO simply stays off (local login
		// keeps working unless lockdown is configured).
		discoverCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		client, err := oidc.New(discoverCtx, oc, []byte(cfg.JWTSecret))
		cancel()
		if err != nil {
			logger.Error("oidc_init_failed", "err", err)
		} else {
			api.SetOIDCProvider(client)
		}
	}

	if wp, err := webpush.New(cfg.DataDir); err != nil {
		logger.Warn("webpush_init_failed", "err", err)
	} else {
		api.SetWebPushManager(wp)
		api.SetJobNotifier(wp.NotifyJob)
	}
	api.SetJobsHistoryDir(cfg.DataDir)

	// Repair installs that still carry the issue #14 broken mount/automount
	// units: the templates are only regenerated on disk re-init, so the
	// upgrade itself must rewrite them once at daemon startup.
	if changed, err := api.ReconcileGeneratedMountUnits(context.Background()); err != nil {
		logger.Warn("mount_unit_reconcile_failed", "err", err, "units", changed)
	} else if len(changed) > 0 {
		logger.Info("mount_units_reconciled", "units", changed)
	}

	// Every subsystem the HTTP surface needs, named: the registry is the
	// api.RouterDeps struct, so a new collaborator gets a field here and
	// in the struct definition instead of a 28th positional argument.
	router, apiHandler := api.NewRouter(api.RouterDeps{
		Cfg:               cfg,
		Libvirt:           lv,
		Compute:           computeBackend,
		Auth:              authMgr,
		GlobalRateLimiter: globalRateLimiter,
		LoginLimiter:      loginLimiter,
		Jail:              jail,
		Users:             userStore,
		Events:            hub,
		VMMetrics:         metrics,
		HostMetrics:       hostMetrics,
		Audit:             auditLogger,
		Settings:          settingsStore,
		Tokens:            tokensStore,
		Nodes:             nodesReg,
		BackupStore:       backupStore,
		BackupRunner:      backupRunner,
		Notifier:          notifier,
		FirewallStore:     fwStore,
		FirewallMgr:       fwMgr,
		VMSchedStore:      vmSchedStore,
		VMScheduler:       vmScheduler,
		HostSchedStore:    hostSchedStore,
		HostScheduler:     hostScheduler,
		MetricHistory:     metricHist,
		Alerter:           alerter,
		IncusMetrics:      incusMetrics,
	})

	// Orphaned SSH transfer files: a crash between a spool and its
	// publish leaves files nobody will fetch again. The job table is
	// empty by definition this early, so both staging areas can be
	// cleared unconditionally.
	if n, err := apiHandler.Startup(); err != nil {
		slog.Warn("ssh_transfer_sweep_failed", "err", err.Error())
	} else if n > 0 {
		slog.Info("ssh_transfer_orphans_swept", "count", n)
	}

	serveHTTP(serveDeps{
		logger:     logger,
		cfg:        cfg,
		tlsConfig:  tlsConfig,
		tlsMode:    tlsMode,
		settings:   settingsStore,
		eventCtx:   eventCtx,
		handler:    router,
		shutdown:   func() { shutdownApp(cancelEvents, metricHist, authMgr, apiHandler, hub, logger) },
		afterDrain: func() { flushCounters(loginLimiter, logger) },
	})
}
