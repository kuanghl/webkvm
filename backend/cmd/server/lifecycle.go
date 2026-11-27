package main

import (
	"context"
	"log/slog"

	"webkvm/internal/api"
	"webkvm/internal/auth"
	"webkvm/internal/events"
	metrics2 "webkvm/internal/metrics"
)

// shutdownApp tears the process down in the order the subsystems require. It
// used to be the tail of main(); keeping it here makes the ordering explicit
// and keeps the composition root readability budget for wiring.
func shutdownApp(
	cancelEvents context.CancelFunc,
	metricHist *metrics2.TimeSeriesStore,
	authMgr *auth.Manager,
	apiHandler *api.Handler,
	hub *events.Hub,
	logger *slog.Logger,
) {
	// Stop the background collectors FIRST, and persist what they hold.
	//
	// cancelEvents used to be a bare `defer` at the top of main, so it fired as
	// the process was already exiting: TimeSeriesStore.Run reacted by flushing
	// the whole fleet's metrics, but nothing ever waited for that write to
	// finish. Up to a full minute of history for every VM was lost on every
	// restart and every upgrade.
	cancelEvents()
	metricHist.FlushAndWait()

	// Release the auth Manager's background GC goroutine (token blacklist).
	authMgr.Close()

	// Stop the SSH-machines SFTP session GC and cancel in-flight file transfers
	// before we start tearing down HTTP.
	apiHandler.Close()

	// Disconnect SSE clients BEFORE waiting on the server.
	//
	// srv.Shutdown waits for in-flight requests to return, and an SSE stream
	// never returns on its own — /api/events blocks until the client
	// disconnects or its channel closes. With a browser tab open on the UI,
	// every single shutdown therefore burned the full 10s timeout and exited 1,
	// which systemd logged as "webkvm.service: Failed with result 'exit-code'"
	// on every restart and upgrade. Closing the hub ends those handlers
	// immediately, so Shutdown completes in milliseconds.
	hub.Close()

}

// flushCounters runs AFTER the HTTP server drained: the login limiter writes
// its window at most once per second, and flushing before the drain would drop
// the counters of the requests still completing.
func flushCounters(loginLimiter *auth.LoginRateLimiter, logger *slog.Logger) {
	if err := loginLimiter.Flush(); err != nil {
		logger.Warn("ratelimit_flush_failed", "err", err)
	}
}
