package libvirtbackup

import (
	"time"

	"webkvm/internal/sysutil"
)

// hostRunner executes virsh for the checkpoint helpers. A package variable with
// a setter so tests inject MockCommandRunner instead of a live libvirt.
var hostRunner sysutil.CommandRunner = sysutil.DefaultRunner

// SetRunner replaces the command runner (tests).
func SetRunner(r sysutil.CommandRunner) {
	if r != nil {
		hostRunner = r
	}
}

const hostCommandTimeout = 15 * time.Second

// virsh runs one bounded virsh command and returns its output.
func virsh(args ...string) ([]byte, error) {
	return hostRunner.RunWithTimeout("virsh", hostCommandTimeout, args...)
}

// virshOutput is virsh for parsed output (checkpoint names).
func virshOutput(args ...string) ([]byte, error) {
	return hostRunner.RunWithTimeout("virsh", hostCommandTimeout, args...)
}
