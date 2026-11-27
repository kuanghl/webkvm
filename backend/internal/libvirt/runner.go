package libvirt

import (
	"context"
	"time"

	"webkvm/internal/sysutil"
)

// hostRunner executes the host commands the bridge/network and SMB code needs
// (ip, sysctl, systemctl, mount, systemd-escape, smbclient). It is a package
// variable so tests can inject a MockCommandRunner instead of touching the
// host's real network configuration.
var hostRunner sysutil.CommandRunner = sysutil.DefaultRunner

// SetRunner replaces the command runner (tests).
func SetRunner(r sysutil.CommandRunner) {
	if r != nil {
		hostRunner = r
	}
}

// hostCommandTimeout bounds one host command. Bridge setup is a handful of
// local netlink calls; anything longer means a hung kernel or a stuck
// systemctl, and the caller must fail instead of blocking a request.
const hostCommandTimeout = 15 * time.Second

// runHost runs one host command and returns its combined output.
func runHost(name string, args ...string) ([]byte, error) {
	return hostRunner.RunWithTimeout(name, hostCommandTimeout, args...)
}

// runHostOutput runs one host command and returns stdout only. Used where the
// result is parsed (interface addresses, unit names, mount detection): a
// warning on stderr would otherwise corrupt the value.
func runHostOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), hostCommandTimeout)
	defer cancel()
	if or, ok := hostRunner.(sysutil.OutputCommandRunner); ok {
		return or.RunOutput(ctx, name, args...)
	}
	return hostRunner.Run(ctx, name, args...)
}
