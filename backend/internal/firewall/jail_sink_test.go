package firewall

import (
	"context"
	"strings"
	"testing"
	"time"

	"webkvm/internal/sysutil"
)

// The jail_blacklist set is owned by this package now: netguard calls these
// methods instead of forking `nft add element` against a table it does not own.
func TestAddJailBanCreatesTableAndSet(t *testing.T) {
	old := hostRunner
	t.Cleanup(func() { SetRunner(old) })

	var calls []string
	SetRunner(&sysutil.MockCommandRunner{
		Handler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(append([]string{name}, args...), " "))
			return nil, nil
		},
	})

	m := NewManager(NewStore(t.TempDir()), nil, 8080, nil)
	if err := m.AddJailBan("198.51.100.7", 10*time.Minute); err != nil {
		t.Fatalf("AddJailBan: %v", err)
	}
	if len(calls) != 3 {
		t.Fatalf("want table+set+element, got %v", calls)
	}
	if !strings.Contains(calls[0], "add table ip webkvm") {
		t.Fatalf("first call must create the table: %v", calls[0])
	}
	if !strings.Contains(calls[1], "add set ip webkvm jail_blacklist") {
		t.Fatalf("second call must create the set: %v", calls[1])
	}
	if !strings.Contains(calls[2], "{ 198.51.100.7 timeout 600s }") {
		t.Fatalf("element call = %v", calls[2])
	}
}

func TestRemoveJailBanTreatsMissingSetAsSuccess(t *testing.T) {
	old := hostRunner
	t.Cleanup(func() { SetRunner(old) })

	SetRunner(&sysutil.MockCommandRunner{
		Handler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("Error: Could not process rule: No such file or directory"), context.Canceled
		},
	})
	m := NewManager(NewStore(t.TempDir()), nil, 8080, nil)
	if err := m.RemoveJailBan("198.51.100.7"); err != nil {
		t.Fatalf("a missing set means the IP is not blocked: %v", err)
	}
}

// A non-IPv4 value must be refused before it reaches nft (it would abort the
// whole transaction).
func TestJailBanRejectsNonIPv4(t *testing.T) {
	m := NewManager(NewStore(t.TempDir()), nil, 8080, nil)
	if err := m.AddJailBan("::1", time.Minute); err == nil {
		t.Fatal("IPv6 must be rejected")
	}
	if err := m.AddJailBan("not-an-ip", time.Minute); err == nil {
		t.Fatal("garbage must be rejected")
	}
}
