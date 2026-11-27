package libvirt

import (
	"context"
	"strings"
	"testing"

	"webkvm/internal/sysutil"
)

// The bridge/network code used to fork ip(8) directly; these tests pin the
// CommandRunner seam and that parsed output is taken from stdout only.
func TestDefaultUplinkUsesRunner(t *testing.T) {
	old := hostRunner
	t.Cleanup(func() { SetRunner(old) })

	var got []string
	SetRunner(&sysutil.MockCommandRunner{
		OutputHandler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			got = append(got, name+" "+strings.Join(args, " "))
			return []byte("default via 192.168.4.1 dev eno1 proto dhcp metric 100\n"), nil
		},
	})

	if up := defaultUplink(); up != "eno1" {
		t.Fatalf("defaultUplink = %q, want eno1", up)
	}
	if len(got) != 1 || got[0] != "ip -4 route show default" {
		t.Fatalf("unexpected commands: %v", got)
	}
	if !carriesDefaultRoute("eno1") {
		t.Fatal("carriesDefaultRoute must match the device of the default route")
	}
	if carriesDefaultRoute("eno2") {
		t.Fatal("carriesDefaultRoute must not match another device")
	}
}

// A runner that only implements Run (no stdout-only capability) still works:
// the helper falls back to the combined output.
func TestRunHostOutputFallsBackToRun(t *testing.T) {
	old := hostRunner
	t.Cleanup(func() { SetRunner(old) })

	SetRunner(&sysutil.MockCommandRunner{
		Handler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("default via 10.0.0.1 dev eth9\n"), nil
		},
	})
	if up := defaultUplink(); up != "eth9" {
		t.Fatalf("defaultUplink = %q, want eth9 (combined fallback)", up)
	}
}
