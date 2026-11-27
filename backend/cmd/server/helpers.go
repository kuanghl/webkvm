package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"webkvm/internal/config"
	"webkvm/internal/libvirt"
)

// retryLibvirtConnect attempts to establish the libvirt connection in the
// background with exponential backoff (10s → 20s → 40s → 60s cap). Once
// connected it runs EnsureDefaults, stale-import cleanup, and CIFS secret
// loading — the same initialisation the main path performs when the initial
// lv.Open() succeeds. Stops when ctx is cancelled (server shutdown).
func retryLibvirtConnect(ctx context.Context, logger *slog.Logger, lv *libvirt.Connector, cfg *config.Config) {
	backoff := 10 * time.Second
	maxBackoff := 60 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if err := lv.Open(); err != nil {
				logger.Warn("libvirt_retry_failed", "backoff", backoff.String(), "err", err)
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
				continue
			}
			logger.Info("libvirt_reconnected", "uri", cfg.LibvirtURI)
			lv.EnsureDefaults()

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
			if err := libvirt.LoadCIFSSecrets(lv); err != nil {
				logger.Warn("cifs_secrets_load_failed", "err", err.Error())
			}
			if err := libvirt.VerifyCIFSSecretsConsistency(ctx, lv); err != nil {
				logger.Warn("cifs_secrets_inconsistent", "err", err.Error())
			}
			if err := libvirt.LoadCHAPSecrets(lv); err != nil {
				logger.Warn("chap_secrets_load_failed", "err", err.Error())
			}
			if err := libvirt.VerifyCHAPSecretsConsistency(ctx, lv); err != nil {
				logger.Warn("chap_secrets_inconsistent", "err", err.Error())
			}
			return
		}
	}
}

// perIPLimitExempt returns the netguard exemption for the per-IP
// connection cap: loopback, WEBKVM_TRUSTED_PROXY_CIDRS (the same env
// list the request/audit logger trusts for X-Forwarded-For) and the
// live server.trusted_cidrs setting.
func perIPLimitExempt(settings interface{ GetList(string) []string }) func(string) bool {
	envCIDRs := parseCIDRList(strings.Split(os.Getenv("WEBKVM_TRUSTED_PROXY_CIDRS"), ","))
	return func(host string) bool {
		ip := net.ParseIP(host)
		if ip == nil {
			return false
		}
		if ip.IsLoopback() {
			return true
		}
		for _, n := range envCIDRs {
			if n.Contains(ip) {
				return true
			}
		}
		if settings != nil {
			for _, n := range parseCIDRList(settings.GetList("server.trusted_cidrs")) {
				if n.Contains(ip) {
					return true
				}
			}
		}
		return false
	}
}

func parseCIDRList(items []string) []*net.IPNet {
	var out []*net.IPNet
	for _, c := range items {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(c)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// effectiveBindAddr refuses a plaintext non-loopback listener unless the
// operator explicitly opted into it. TLS-fronted installs and loopback keep
// the requested address.
func effectiveBindAddr(bind string, tlsEnabled, allowInsecure bool) string {
	if tlsEnabled || allowInsecure || isLoopbackBind(bind) {
		return bind
	}
	return "127.0.0.1"
}

// isLoopbackBind reports whether a listen host is loopback-only. An empty
// host or an unspecified address (0.0.0.0, ::) listens on every interface.
func isLoopbackBind(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}
