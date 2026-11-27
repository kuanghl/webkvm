package netguard

import (
	"time"

	"webkvm/internal/sysutil"
)

// hostRunner executes the nft calls that install and lift kernel bans. A
// package variable with a setter so tests inject MockCommandRunner instead of
// touching the host's netfilter.
var hostRunner sysutil.CommandRunner = sysutil.DefaultRunner

// SetRunner replaces the command runner (tests).
func SetRunner(r sysutil.CommandRunner) {
	if r != nil {
		hostRunner = r
	}
}

const hostCommandTimeout = 15 * time.Second

// runHost runs one bounded host command.
func runHost(name string, args ...string) ([]byte, error) {
	return hostRunner.RunWithTimeout(name, hostCommandTimeout, args...)
}
