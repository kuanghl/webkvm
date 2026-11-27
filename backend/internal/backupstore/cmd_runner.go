package backupstore

import (
	"context"
	"time"

	"webkvm/internal/sysutil"
)

// hostRunner executes the host commands backup targets need (systemctl for
// mount units, systemd-escape for unit names). A package variable with a setter
// so tests inject MockCommandRunner instead of creating real systemd units.
var hostRunner sysutil.CommandRunner = sysutil.DefaultRunner

// SetRunner replaces the command runner (tests).
func SetRunner(r sysutil.CommandRunner) {
	if r != nil {
		hostRunner = r
	}
}

const hostCommandTimeout = 15 * time.Second

// runHost runs one bounded host command (combined output).
func runHost(name string, args ...string) ([]byte, error) {
	return hostRunner.RunWithTimeout(name, hostCommandTimeout, args...)
}

// runHostOutput runs one bounded host command and returns stdout only, for
// values that are parsed (systemd-escape unit names).
func runHostOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), hostCommandTimeout)
	defer cancel()
	if or, ok := hostRunner.(sysutil.OutputCommandRunner); ok {
		return or.RunOutput(ctx, name, args...)
	}
	return hostRunner.Run(ctx, name, args...)
}
