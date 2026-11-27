package api

import (
	"context"
	"time"

	"webkvm/internal/sysutil"
)

// hostRunner executes the host commands the API layer needs outside the
// hypervisor seam: ip(8) for interface/bond management, systemctl for unit
// control, nft-adjacent probes, mountpoint, logger and systemd-run.
//
// It is a package variable with a setter so tests inject MockCommandRunner
// instead of depending on the host's network, systemd units or init system.
// Handlers that need a request-derived deadline should call ipRun /
// runHostCtx with r.Context(); the helpers here bound themselves.
var hostRunner sysutil.CommandRunner = sysutil.DefaultRunner

// SetHostRunner replaces the command runner (tests).
func SetHostRunner(r sysutil.CommandRunner) {
	if r != nil {
		hostRunner = r
	}
}

// apiHostCommandTimeout bounds one host command run without a request context
// (scheduled jobs, startup probes).
const apiHostCommandTimeout = 15 * time.Second

// runHostCtx runs a host command bounded by the request context.
func runHostCtx(ctx context.Context, name string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, apiHostCommandTimeout)
	defer cancel()
	return hostRunner.Run(cctx, name, args...)
}

// runHost runs a host command with its own deadline.
func runHost(name string, args ...string) ([]byte, error) {
	return hostRunner.RunWithTimeout(name, apiHostCommandTimeout, args...)
}

// runHostOutput runs a host command and returns stdout only (parsed results).
func runHostOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), apiHostCommandTimeout)
	defer cancel()
	if or, ok := hostRunner.(sysutil.OutputCommandRunner); ok {
		return or.RunOutput(ctx, name, args...)
	}
	return hostRunner.Run(ctx, name, args...)
}
