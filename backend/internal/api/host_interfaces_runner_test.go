package api

import (
	"context"
	"strings"
	"testing"

	"webkvm/internal/sysutil"
)

// The host-interface API used to fork ip(8) directly (44 call sites), with no
// CommandRunner and no context: a hung netlink call blocked the request and the
// logic could only be exercised against the real host. These tests pin the seam.
func TestGlobalAddrsUsesRunner(t *testing.T) {
	var got [][]string
	old := hostIfaceRunner
	t.Cleanup(func() { hostIfaceRunner = old })
	SetHostIfaceRunner(&sysutil.MockCommandRunner{
		Handler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			got = append(got, append([]string{name}, args...))
			return []byte("2: eno1    inet 192.168.4.171/24 brd 192.168.4.255 scope global eno1\n"), nil
		},
	})

	addrs := globalAddrs(context.Background(), "eno1")
	if len(addrs) != 1 || addrs[0] != "192.168.4.171/24" {
		t.Fatalf("unexpected addresses: %v", addrs)
	}
	if len(got) != 1 {
		t.Fatalf("want one ip call, got %d", len(got))
	}
	want := []string{"ip", "-o", "addr", "show", "dev", "eno1", "scope", "global"}
	if strings.Join(got[0], " ") != strings.Join(want, " ") {
		t.Fatalf("argv = %v, want %v", got[0], want)
	}
}

// A failing ip(8) must degrade to "this interface has no global IPv4" instead
// of propagating an error the caller cannot act on.
func TestHasGlobalIPv4ToleratesRunnerFailure(t *testing.T) {
	old := hostIfaceRunner
	t.Cleanup(func() { hostIfaceRunner = old })
	SetHostIfaceRunner(&sysutil.MockCommandRunner{
		Handler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte(`Cannot find device "nope"`), context.DeadlineExceeded
		},
	})
	if ip, ok := hasGlobalIPv4(context.Background(), "nope"); ok || ip != "" {
		t.Fatalf("want no address on failure, got %q/%v", ip, ok)
	}
}
