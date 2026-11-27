package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"webkvm/internal/audit"
	"webkvm/internal/auth"
	"webkvm/internal/config"
	"webkvm/internal/configstore"
	"webkvm/internal/tokens"
	"webkvm/internal/user"
)

// identity is the credential and audit side of the app: the JWT/session
// manager, the two rate limiters, the user and API-token stores and the audit
// log.
type identity struct {
	auth          *auth.Manager
	globalLimiter *auth.GlobalRateLimiter
	loginLimiter  *auth.LoginRateLimiter
	users         *user.Store
	tokens        *tokens.Store
	audit         *audit.Logger
}

type identityDeps struct {
	cfg      *config.Config
	settings *configstore.Store
	logger   *slog.Logger
	tlsMode  TLSMode
	eventCtx context.Context
}

// wireIdentity builds the credential subsystems and returns them with a
// cleanup function.
//
// The cleanup exists because this code used to run inline in main: both the
// rate limiter and the audit log own background resources, and the audit log
// must be closed LAST on shutdown. Extracted naively, those `defer`s would fire
// when wireIdentity returns, stopping the limiter sweeper and closing the audit
// log while the server is still starting.
func wireIdentity(d identityDeps) (*identity, func()) {
	cfg := d.cfg
	settingsStore := d.settings
	logger := d.logger
	tlsMode := d.tlsMode
	eventCtx := d.eventCtx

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
		for {
			select {
			case <-eventCtx.Done():
				return
			case <-t.C:
			}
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

	// Same order as the defers this replaces (LIFO): audit first, limiter last.
	cleanup := func() {
		auditLogger.Close()
		globalRateLimiter.Close()
	}
	return &identity{
		auth:          authMgr,
		globalLimiter: globalRateLimiter,
		loginLimiter:  loginLimiter,
		users:         userStore,
		tokens:        tokensStore,
		audit:         auditLogger,
	}, cleanup
}
