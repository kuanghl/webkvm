package main

// serveHTTP owns the transport lifecycle: the http.Server, the TLS handshake
// hardening (aggregated error log, per-peer cooldown, per-IP connection cap),
// the accept loop and the graceful shutdown. main() hands it a handler and an
// application-teardown hook instead of carrying this policy inline.
import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"crypto/tls"

	"webkvm/internal/config"
	"webkvm/internal/netguard"
)

// serveDeps is everything the transport needs from the composition root.
type serveDeps struct {
	logger    *slog.Logger
	cfg       *config.Config
	tlsConfig *tls.Config
	tlsMode   TLSMode
	settings  interface{ GetList(string) []string }
	eventCtx  context.Context
	handler   http.Handler
	// shutdown runs the application teardown before the HTTP server drains.
	shutdown func()
	// afterDrain runs once the server stopped serving (counter flush).
	afterDrain func()
}

func serveHTTP(d serveDeps) {
	srv := &http.Server{
		Addr:    net.JoinHostPort(d.cfg.BindAddr, fmt.Sprintf("%d", d.cfg.Port)),
		Handler: d.handler,
		// ReadHeaderTimeout caps how long the client may take to send
		// the request headers (slowloris protection). 30s is
		// generous for browsers and proxies on a LAN.
		ReadHeaderTimeout: 30 * time.Second,
		// WriteTimeout is the upper bound for the full request →
		// response cycle. We allow 30 minutes so a 5 GB import
		// (upload + extract + libvirt define) can finish without
		// the server preemptively closing the connection. There is
		// no ReadTimeout set, so the client can take as long as it
		// needs for the request body (the actual upload).
		WriteTimeout: 30 * time.Minute,
		// IdleTimeout kills keep-alive sockets that go silent for
		// too long; protects against leaked goroutines on dropped
		// clients.
		IdleTimeout: 120 * time.Second,
	}
	if d.tlsConfig != nil {
		srv.TLSConfig = d.tlsConfig
	}

	// Connection-level hardening.
	//
	// net/http logs one line per failed TLS handshake. A client that
	// rejects our certificate and retries without backoff (a browser
	// left open on a self-signed cert does exactly this, at ~80
	// attempts/second) therefore turns an unauthenticated peer into an
	// unbounded log writer — measured at ~2 GB of journal per day, with
	// the process pinned at 25% CPU. Collapse repeats into a periodic
	// summary so the signal survives but the volume does not.
	tlsErrLog := netguard.NewAggregatingWriter(nil, func(msg string, count int, first, last time.Time) {
		d.logger.Warn("listener_errors_suppressed",
			"sample", msg,
			"suppressed", count,
			"window_s", int(last.Sub(first).Seconds()),
		)
	}, netguard.DefaultFlushInterval)
	defer tlsErrLog.Close()
	srv.ErrorLog = netguard.NewErrorLog(tlsErrLog)

	// Suppressing the log bounds disk use but not CPU: the handshake is
	// already paid for by the time anything is logged. The cooldown
	// refuses a looping peer at accept() time, before any crypto runs,
	// which is what actually reclaims the CPU. A client that trusts the
	// certificate never fails a handshake and so can never be throttled.
	handshakeCooldown := netguard.NewCooldown(netguard.DefaultFailureThreshold, netguard.DefaultCooldown)
	handshakeCooldown.OnTrip = func(ip string, failures int, until time.Time) {
		d.logger.Warn("tls_handshake_cooldown",
			"peer", ip,
			"failures", failures,
			"until", until.Format(time.RFC3339),
			"hint", "peer is rejecting the server certificate in a retry loop; trust /api/system/cert on that host",
		)
	}
	tlsErrLog.Observer = handshakeCooldown.Observe
	// Drop expired entries so a scan from many distinct source IPs
	// cannot grow the tracking map without bound.
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-d.eventCtx.Done():
				return
			case <-t.C:
				handshakeCooldown.Sweep()
			}
		}
	}()

	go func() {
		d.logger.Info("server_starting",
			"addr", srv.Addr,
			"data_dir", d.cfg.DataDir,
			"public_host", d.cfg.PublicHost,
			"tls_mode", string(d.tlsMode),
			"per_ip_conn_limit", netguard.DefaultPerIPLimit,
		)

		ln, lerr := net.Listen("tcp", srv.Addr)
		if lerr != nil {
			d.logger.Error("server_failed", "err", lerr)
			os.Exit(1)
		}
		// Cap simultaneous connections per source IP so one runaway
		// client cannot exhaust file descriptors or crowd out other
		// users. The cap is per IP, not global: a single global limit
		// would let one abusive peer deny service to everyone.
		limited := netguard.NewLimitListener(ln, netguard.DefaultPerIPLimit)
		limited.Cooldown = handshakeCooldown
		// Loopback and trusted reverse proxies carry every user's
		// traffic from a single IP; capping them would make SSE and
		// console streams starve everyone behind the proxy (502s).
		limited.Exempt = perIPLimitExempt(d.settings)
		limited.OnReject = func(ip string, active int) {
			// Routed through the same aggregator: a peer hitting the
			// cap is by definition looping, so per-event logging here
			// would recreate the amplification we just fixed.
			fmt.Fprintf(tlsErrLog, "conn limit reached for %s: %d active\n", ip, active)
		}

		// Return temporary startup allocations to the OS before serving.
		debug.FreeOSMemory()

		var serveErr error
		if d.tlsConfig != nil {
			// With TLSConfig.GetCertificate or Certificates set, the
			// certificate is resolved from the config, not from disk,
			// so ServeTLS needs no file arguments.
			serveErr = srv.ServeTLS(limited, "", "")
		} else {
			serveErr = srv.Serve(limited)
		}
		if serveErr != nil && serveErr != http.ErrServerClosed {
			d.logger.Error("server_failed", "err", serveErr)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	// SIGHUP is intentionally ignored. The service unit uses it for
	// `systemctl reload`, and the config is loaded once at startup
	// (not re-read), so there is nothing to do. Without this, Go's
	// default behavior would exit on SIGHUP, which combined with
	// Restart=always would make every reload silently restart the
	// process.
	signal.Ignore(syscall.SIGHUP)
	<-quit

	d.logger.Info("shutting_down")
	if d.shutdown != nil {
		// Application-level teardown (collectors, SSE hub, sessions) runs
		// before the HTTP server waits for in-flight requests, or an open SSE
		// stream would hold the shutdown for the full timeout.
		d.shutdown()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		d.logger.Error("forced_shutdown", "err", err)
		os.Exit(1)
	}
	if d.afterDrain != nil {
		d.afterDrain()
	}
	d.logger.Info("server_stopped")
}
