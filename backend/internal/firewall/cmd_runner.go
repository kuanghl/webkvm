package firewall

import (
	"context"
	"time"

	"webkvm/internal/sysutil"
)

// hostRunner executes nft/iptables/ip. A package variable with a setter so
// tests inject MockCommandRunner and assert exactly which ruleset was checked
// and applied, instead of needing root and a live netfilter.
var hostRunner sysutil.CommandRunner = sysutil.DefaultRunner

// SetRunner replaces the command runner (tests).
func SetRunner(r sysutil.CommandRunner) {
	if r != nil {
		hostRunner = r
	}
}

const hostCommandTimeout = 15 * time.Second

// runHost runs one bounded host command (combined output: nft errors come on
// stderr and are quoted back to the operator).
func runHost(name string, args ...string) ([]byte, error) {
	return hostRunner.RunWithTimeout(name, hostCommandTimeout, args...)
}

// runHostOutput runs one bounded host command and returns stdout only, for
// listings that are parsed (`nft list table`, `ip -o addr`).
func runHostOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), hostCommandTimeout)
	defer cancel()
	if or, ok := hostRunner.(sysutil.OutputCommandRunner); ok {
		return or.RunOutput(ctx, name, args...)
	}
	return hostRunner.Run(ctx, name, args...)
}
