package api

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"webkvm/internal/appliances"
	"webkvm/internal/audit"
	"webkvm/internal/auth"
	"webkvm/internal/backupstore"
	"webkvm/internal/cloudinit"
	"webkvm/internal/compute"
	"webkvm/internal/compute/incus"
	"webkvm/internal/config"
	"webkvm/internal/configstore"
	"webkvm/internal/events"
	"webkvm/internal/firewall"
	"webkvm/internal/hainstall"
	"webkvm/internal/helperscripts"
	"webkvm/internal/hostsched"
	"webkvm/internal/libvirt"
	"webkvm/internal/metrics"
	"webkvm/internal/models"
	"webkvm/internal/monitor"
	"webkvm/internal/netguard"
	"webkvm/internal/nodes"
	"webkvm/internal/notify"
	"webkvm/internal/sshmachines"
	"webkvm/internal/sysutil"
	"webkvm/internal/teams"
	"webkvm/internal/tokens"
	"webkvm/internal/user"
	"webkvm/internal/vmsched"
	"webkvm/internal/volumes"
	"webkvm/internal/webpush"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
)

// RouterDeps is the registry of subsystems the HTTP surface needs: one
// named field per collaborator, in dependency order. It replaces a
// 27-argument call — a wall of positionally-typed values that no eye or
// compiler can check against the caller — with a list in which every
// subsystem is named at both ends.
type RouterDeps struct {
	Cfg               *config.Config
	Libvirt           *libvirt.Connector
	Compute           compute.Backend
	Auth              *auth.Manager
	GlobalRateLimiter *auth.GlobalRateLimiter
	LoginLimiter      *auth.LoginRateLimiter
	Jail              *netguard.Jail
	Users             *user.Store
	Events            *events.Hub
	VMMetrics         *libvirt.MetricsCollector
	HostMetrics       *libvirt.HostMetricsCollector
	// OIDC is the optional SSO provider; WebPush is the optional browser push
	// manager. Both used to be package globals.
	OIDC    OIDCProvider
	WebPush *webpush.Manager
	// LibvirtPool is the shared pool of remote libvirt connections. It used to
	// be read from the libvirt package default, which made "SetDefaultPool must
	// run before NewRouter" an invisible ordering contract.
	LibvirtPool *libvirt.Pool
	// JobNotifier receives terminal job states (browser push). Optional.
	JobNotifier    func(owner, name, status, detail string)
	Audit          *audit.Logger
	Settings       *configstore.Store
	Tokens         *tokens.Store
	Nodes          *nodes.Registry
	BackupStore    *backupstore.Store
	BackupRunner   *backupstore.Runner
	Notifier       *notify.Notifier
	FirewallStore  *firewall.Store
	FirewallMgr    *firewall.Manager
	VMSchedStore   *vmsched.Store
	VMScheduler    *vmsched.Scheduler
	HostSchedStore *hostsched.Store
	HostScheduler  *hostsched.Scheduler
	MetricHistory  *metrics.TimeSeriesStore
	Alerter        *metrics.AlertEngine
	IncusMetrics   *incus.MetricsCollector
}

func configuredCORSOrigins(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' })
}

// newHandler builds the API Handler and every derived collaborator from
// the subsystems NewRouter receives, and runs the one-shot wiring that
// needs a Handler to exist (scheduled-upgrade callback, media dirs, the
// SFTP session registry and the transfer manager). NewRouter stays the
// thin composition root: middleware + route table + this construction.
func newHandler(deps RouterDeps) *Handler {
	cfg := deps.Cfg
	snippetsStore, _ := cloudinit.NewSnippetStore(cfg.DataDir)
	volumeOwners, _ := volumes.New(cfg.DataDir)
	teamStore, teamErr := teams.New(cfg.DataDir)
	if teamErr != nil {
		slog.Error("loading teams", "error", teamErr)
	}

	var clusterFW *firewall.ClusterManager
	if deps.FirewallStore != nil {
		if manager, err := firewall.NewClusterManager(deps.FirewallStore.ClusterProfilePath(), nil); err == nil {
			clusterFW = manager
		}
	}

	h := &Handler{
		lv:              deps.Libvirt,
		compute:         deps.Compute,
		auth:            deps.Auth,
		loginLimiter:    deps.LoginLimiter,
		jail:            deps.Jail,
		userStore:       deps.Users,
		teams:           teamStore,
		volumeOwners:    volumeOwners,
		reservations:    newQuotaReservations(),
		workloadStarter: NewWorkloadStarter(deps.Compute, deps.Users),
		cfg:             cfg,
		hub:             deps.Events,
		gs:              newGroupsStore(cfg.GroupsFile()),
		appStore:        appliances.NewStore(cfg.AppliancesFile()),
		helperScripts:   helperscripts.NewStore(cfg.HelperScriptsFile()),
		metrics:         deps.VMMetrics,
		hostMetrics:     deps.HostMetrics,
		audit:           deps.Audit,
		settings:        deps.Settings,
		tokens:          deps.Tokens,
		nodes:           deps.Nodes,
		sshKeys:         nodes.SharedSSHKeyStore(cfg.DataDir),
		libvirtPool:     deps.LibvirtPool,
		jobs:            newJobRegistry(cfg.DataDir),
		backupStore:     deps.BackupStore,
		backupRunner:    deps.BackupRunner,
		notifier:        deps.Notifier,
		fwStore:         deps.FirewallStore,
		fwMgr:           deps.FirewallMgr,
		clusterFW:       clusterFW,
		haInstall:       hainstall.New(cfg.DataDir, sysutil.DefaultRunner),
		vmSchedStore:    deps.VMSchedStore,
		vmScheduler:     deps.VMScheduler,
		hostSched:       deps.HostSchedStore,
		hostScheduler:   deps.HostScheduler,
		snippets:        snippetsStore,
		metricHist:      deps.MetricHistory,
		alerter:         deps.Alerter,
		incusMetrics:    deps.IncusMetrics,
		webauthn:        auth.NewWebAuthnManager(cfg),
		workloads:       newWorkloadStore(cfg.DataDir),
		StartedAt:       time.Now(),
		hostMonitor:     monitor.NewHostMonitor(),
		oidc:            deps.OIDC,
		webPush:         deps.WebPush,
		machines:        sshmachines.NewStore(cfg.SSHMachinesFile(), cfg.SSHMachineSecretsFile()),
	}
	// Job events are owner-filtered by the SSE handler, exactly like the REST
	// endpoints; without a hub (tests) publishing is a no-op.
	if deps.Events != nil {
		bus := deps.Events
		h.jobsRegistry().setSink(func(j models.DownloadJob) {
			bus.Broadcast(events.Event{
				Type:      "job",
				Timestamp: time.Now().Unix(),
				Data:      j,
			})
		})
	}
	h.jobsRegistry().setNotifier(deps.JobNotifier)

	if h.libvirtPool == nil {
		// Tests (and any caller that has not built a pool) keep the historical
		// behaviour instead of nil-panicking on the first remote operation.
		h.libvirtPool = libvirt.DefaultPool()
	}
	// The SSH-machines subsystem is built as one module: construction and
	// shutdown order belong with the code that owns the workers.
	h.machineModule = sshmachines.NewModule(h.machines, deps.Events, cfg.DataDir)
	h.sftpSessions = h.machineModule.Sessions
	h.transfers = h.machineModule.Transfers
	// Samples reuse the pooled SSH transport the Files tab already keeps
	// open. The server cache window is a hot-reload setting; the Resources
	// tab picks its own poll interval independently, so polling faster than
	// the TTL simply re-reads the cached sample.
	h.machineModule.Monitor.SetSessions(h.machineModule.Sessions)
	if deps.Settings != nil {
		settings := deps.Settings
		h.machineModule.Monitor.SetTTLSource(func() time.Duration {
			seconds := settings.GetInt("machines.metrics_ttl_seconds")
			// GetInt reads the file as-is; clamp here too so a hand-edited
			// value cannot freeze the panel for days.
			if seconds < 2 {
				seconds = 5
			} else if seconds > 300 {
				seconds = 300
			}
			return time.Duration(seconds) * time.Second
		})
	}

	// Wire the scheduled-upgrade callback now that the Handler exists.
	if deps.HostScheduler != nil {
		deps.HostScheduler.SetRun(h.runScheduledUpgrade)
	}
	if deps.BackupRunner != nil {
		deps.BackupRunner.SetScheduleSuccessHook(h.verifyScheduledRun)
	}

	h.EnsureMediaDirs()
	// Record volume ownership from the evidence libvirt already has. It
	// runs in the background: until it finishes, requireVolumeAccess keeps
	// using the attachment rule, so nobody is blocked while the pools are
	// scanned.
	go h.migrateVolumeOwnership()
	go h.migrateTeams()
	if h.userStore != nil {
		h.userStore.SetNodeID(localNodeName())
	}
	if h.teams != nil {
		h.teams.SetNodeID(localNodeName())
	}
	if h.nodes != nil && h.userStore != nil {
		go h.clusterUserSyncLoop(context.Background())
	}
	return h
}

func NewRouter(deps RouterDeps) (*chi.Mux, *Handler) {
	// Everything else the route table touches comes in through the
	// Handler (newHandler); only the middleware chain needs a few of the
	// subsystems directly.
	cfg := deps.Cfg
	authMgr := deps.Auth
	globalRateLimiter := deps.GlobalRateLimiter
	us := deps.Users

	r := chi.NewRouter()

	r.Use(middleware.Recoverer)
	// Mounted before everything else so that error responses produced by
	// the middleware below (rate limit, auth, body limit) carry the
	// headers too — a 401 page is still a page a browser renders.
	r.Use(securityHeaders)
	r.Use(requestLogger)
	r.Use(limitRequestBody)
	origins := configuredCORSOrigins(cfg.CORSOrigin)
	// V13-SEC-01: cookie sessions need AllowCredentials when a real
	// cross-origin deployment is configured (explicit origins). A
	// wildcard "*" cannot carry credentials, so it stays as-is
	// (same-origin installs don't need CORS at all).
	allowCreds := len(origins) > 0 && !slices.Contains(origins, "*")
	// No CORS_ORIGIN configured (the default) means same-origin only: the
	// bundled SPA is served by this backend, so no CORS headers are needed.
	// (rs/cors treats an empty origin list as "*", hence the guard.)
	if len(origins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   origins,
			AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token"},
			AllowCredentials: allowCreds,
			MaxAge:           300,
		}))
	}
	SetAllowedOrigins(origins)
	r.Use(authMgr.Middleware)
	// V13-SEC-02: global per-IP rate limit. Mounted AFTER the JWT
	// middleware so the Bearer exemption can only match already-validated
	// API-token requests (a forged header is 401'd before we ever see it).
	if globalRateLimiter != nil {
		r.Use(globalRateLimiter.Middleware)
	}
	r.Use(auth.SessionEnforcer(
		us.SessionStatus,
		// Paths the user is allowed to hit with must_change=true. The
		// epoch/active checks still apply to them (a revoked token gets 401).
		// /api/auth/me|logout|refresh — so the frontend can detect the flag
		// and establish a fresh, current-epoch token. Registering a passkey
		// or enabling 2FA is NOT allowed while a password change is pending.
		// /api/users/me/password — the actual recovery path.
		// /api/health, cert, webhook — public paths (no identity attached).
		"/api/auth/me",
		"/api/auth/logout",
		"/api/auth/refresh",
		"/api/users/me/password",
		"/api/health",
		"/api/system/cert",
		"/api/alerts/webhook",
	))

	h := newHandler(deps)

	r.Get("/console/{id}", h.ConsolePage)
	r.Mount("/static", staticRouter())

	// Cover images are served like static assets so they can be used
	// directly in <img src="..."> without an Authorization header.
	// UUID-in-URL acts as the access control (consistent with the VNC
	// console pattern in the original design brief).
	r.Group(func(r chi.Router) {
		r.Get("/api/covers/{path}", h.ServeCover)
		r.Get("/api/media/{id}/raw", h.GetMediaRaw)
		// Branding has to be readable before login: the logo and the
		// favicon are part of the login screen itself. It exposes only
		// two media references, which are already public via the route
		// above, so there is nothing here to protect.
		r.Get("/api/branding", h.GetBranding)
	})
	h.mountIncusCluster(r)
	r.Get("/api/health", h.Health)
	r.Get("/metrics", h.PrometheusMetrics)
	r.Get("/api/metrics/prometheus", h.PrometheusMetrics)
	r.Get("/api/metrics/grafana-dashboard", h.GrafanaDashboard)
	r.Get("/api/metrics/alert-rules", h.AlertRules)
	r.Post("/api/alerts/webhook", h.AlertmanagerWebhook)
	r.Get("/api/alerts/active", h.ListActiveAlerts)
	r.Get("/api/alerts/incidents", h.ListIncidents)
	r.With(auth.RequireRole(modelsRoleAdmin())).Delete("/api/alerts/incidents/resolved", h.ClearResolvedIncidents)
	r.Get("/api/tags", h.ListAllTags)
	r.Get("/api/teams", h.ListTeams)
	r.With(auth.RequireRole(modelsRoleAdmin())).Post("/api/teams/sync", h.SyncTeams)
	r.With(auth.RequireRole(modelsRoleAdmin())).Post("/api/teams/sync/promote", h.PromoteTeams)
	r.With(auth.RequireRole(modelsRoleAdmin())).Put("/api/teams/{name}", h.PutTeam)
	r.With(auth.RequireRole(modelsRoleAdmin())).Delete("/api/teams/{name}", h.DeleteTeam)
	r.Get("/api/events", h.EventsSSE)
	r.Post("/api/events/ticket", h.EventsTicket)

	// Frontend SPA: serve embedded Svelte build on /. Acts as catch-all
	// for anything that isn't /api/*, /console/* or /static/*, so the
	// Svelte router can handle deep links after a page refresh.
	fh := frontendHandler()
	r.Handle("/*", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p := req.URL.Path
		if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/console") || strings.HasPrefix(p, "/serial") || strings.HasPrefix(p, "/host-terminal") || strings.HasPrefix(p, "/static/") || p == "/metrics" {
			http.NotFound(w, req)
			return
		}
		fh.ServeHTTP(w, req)
	}))

	registerAuthRoutes(r, h, deps)

	// Async jobs (VM clone / snapshot / downloads).
	registerJobRoutes(r, h, deps)

	// User management: restricted to admins, except self-service password change.
	registerUserRoutes(r, h, deps)

	registerVMRoutes(r, h, deps)

	// Admin-only host terminal.
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAtLeast("admin"))
		r.Get("/api/host/terminal", h.HostTerminal)
		r.Post("/api/host/terminal-ticket", h.HostTerminalTicket)
	})

	// Migration from Proxmox VE. Admin-only: the page keeps a list of prepared
	// nodes and the server performs the transfer. Preparing a node asks for
	// its root password, authorises the cluster SSH key, creates a
	// least-privilege API token and pins both host keys.
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAtLeast("admin"))
		r.Get("/api/pve/sources", h.ListPVESources)
		r.Post("/api/pve/probe", h.ProbePVE)
		r.Post("/api/pve/sources", h.AddPVESource)
		r.Post("/api/pve/sources/{host}/test", h.TestPVESource)
		r.Delete("/api/pve/sources/{host}", h.RemovePVESource)
		r.Post("/api/pve/sources/{host}/guests", h.ListPVESourceGuests)
		r.Post("/api/pve/sources/{host}/browse", h.BrowsePVESource)
		r.Post("/api/pve/sources/{host}/preflight", h.PreflightPVESource)
		r.Post("/api/pve/sources/{host}/import", h.ImportFromPVESource)
		r.Post("/api/pve/export", h.ExportToPVE)
		r.Post("/api/pve/discover", h.DiscoverPVEHosts)
	})

	// VM templates.
	registerTemplateRoutes(r, h, deps)

	// Community appliances (curated official disk images). Listing is
	// open to any authenticated user; creating/editing/deleting is
	// admin-only. Deploying requires at least operator.
	registerApplianceRoutes(r, h, deps)

	// Community helper scripts (third-party installers from the
	// community-scripts project). Strictly admin-only in full: third-party shell
	// that runs as root.
	registerHelperScriptRoutes(r, h, deps)

	registerImageRoutes(r, h, deps)

	registerMediaRoutes(r, h, deps)

	registerStorageRoutes(r, h, deps)

	registerNetworkRoutes(r, h, deps)

	registerHostRoutes(r, h, deps)

	registerGroupRoutes(r, h, deps)

	// SSH Machines: named remote hosts over SSH/Telnet/Serial with a
	// terminal bridge and an SFTP file browser. Records carry no
	// secrets (credentials live in the 0600 companion file), but they do
	// name every host, port and account the operator can reach, so the
	// whole read surface rides the "console" capability — the same seam
	// as the terminal, SFTP and transfers below, and the same rule as the
	// VM console group: a viewer with an explicit console grant can open
	// a machine terminal, and without it cannot even enumerate the
	// inventory. Mutations, connection tests and host-key pinning stay
	// operator+.
	registerMachineRoutes(r, h, deps)

	registerMachineTransferRoutes(r, h, deps)

	registerSystemRoutes(r, h, deps)

	// Audit log (read-only). Admin-only — entries carry every user's
	// actions, IPs, and action detail across the whole install.
	registerAuditRoutes(r, h, deps)

	// Settings (config store). Restricted to admins.
	registerSettingsRoutes(r, h, deps)

	// Notifications / alerts. Config reads are for any authenticated
	// user (never expose secrets); mutations, tests and history are
	// admin-only.
	// Admin-only in full: the config carries SMTP recipients, webhook
	// URLs and Telegram chat IDs, and the event log carries the alert
	// history of the whole fleet. Both used to be readable by any
	// authenticated user, viewers included, while the only UI that
	// renders them (NotificationsTab, inside Settings) is admin-only.
	registerNotifyRoutes(r, h, deps)

	// Browser push subscriptions are per authenticated user. The VAPID
	// public key is public by design; subscription mutations only touch
	// the caller's own endpoints.
	registerPushRoutes(r, h, deps)

	// Cloud-Init Studio & Snippets.
	registerCloudInitRoutes(r, h, deps)

	// API tokens (long-lived, for scripting). Owner-only mutations;
	// admins can list/delete any.
	registerTokenRoutes(r, h, deps)

	// Nodes (libvirt hosts the backend can talk to). The local
	// node is auto-created; remote nodes are added by admins.
	// Admin-only in full: a node record is a hypervisor connection
	// descriptor (libvirt URI, host, credentials hints). The Nodes
	// page is admin-only in the sidebar already.
	registerNodeRoutes(r, h, deps)
	h.mountClusterSSH(r)

	// Cluster/HA is an optional module: when modules.cluster_ha is off these
	// routes answer 404 module_not_installed and never touch pcs/pacemaker.
	// The module installer itself is always reachable: it is how an operator
	// turns the optional feature on in the first place.
	registerHAPluginRoutes(r, h, deps)

	registerHARoutes(r, h, deps)

	registerClusterRoutes(r, h, deps)

	registerIncusRoutes(r, h, deps)

	// Backup v2: targets, schedules, jobs, files.
	// Admin-only in full. The target list leaks absolute destination
	// paths, remote hosts, usernames and ports of every backup
	// location; the schedule list leaks which VMs are backed up and
	// when. The Backup page is already admin-only in the sidebar, so
	// no non-admin UI regresses.
	registerBackupTargetRoutes(r, h, deps)
	registerBackupScheduleRoutes(r, h, deps)
	// Was registered at the top level, outside both /api/backup/*
	// groups above, so it inherited no role gate at all: any viewer
	// could read the last 50 jobs of the whole fleet, including VM
	// names, destination paths and error messages with remote hosts.
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/api/backup/jobs", h.ListBackupJobs)
		r.Get("/api/backup/verify-results", h.VerifyResults)
	})
	registerFirewallClusterRoutes(r, h, deps)

	registerFirewallHostRoutes(r, h, deps)

	return r, h
}

// modelsRoleAdmin is a small helper to avoid importing models in the
// router file. Returns the admin role string used by the auth package.
func modelsRoleAdmin() string { return "admin" }
