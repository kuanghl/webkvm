package firewall

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildRulesetIncludesSafetyRails(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	_ = s.Set(VMFirewall{
		VMID: "vm1",
		Rules: []Rule{
			{ID: "r1", Proto: "tcp", Port: 8080, Action: "drop"},
		},
	})
	m := NewManager(s, func(id string) string { return "192.168.50.50" }, 8080, slog.Default())
	m.SetManagementRestriction([]string{"192.168.1.0/24"})
	rs := m.BuildRuleset()
	// SSH is no longer accepted globally; the management drop restricts it.
	if strings.Contains(rs, "tcp dport 22 accept") {
		t.Fatalf("SSH must not be accepted globally:\n%s", rs)
	}
	if !strings.Contains(rs, "tcp dport { 22, 8080 } ip saddr != @mgmt drop") {
		t.Fatalf("ruleset missing the management-port drop:\n%s", rs)
	}
	if !strings.Contains(rs, "tcp dport 8080 drop") {
		t.Fatalf("ruleset missing the VM drop rule:\n%s", rs)
	}
	if !strings.Contains(rs, "192.168.1.0/24") {
		t.Fatalf("ruleset missing the management CIDR:\n%s", rs)
	}
}

// TestBuildRulesetDefaultLeavesManagementPortsOpen pins the fix for an
// install-time lockout: the @mgmt set used to be derived from the host's own
// interface subnets, so every install silently dropped SSH and the web UI for
// any client coming from another network (a routed VLAN, a VPN, a public
// address). The restriction is now opt-in via firewall.management_cidrs.
func TestBuildRulesetDefaultLeavesManagementPortsOpen(t *testing.T) {
	m := NewManager(NewStore(t.TempDir()), nil, 8080, slog.Default())
	rs := m.BuildRuleset()
	if strings.Contains(rs, "@mgmt") {
		t.Fatalf("no management restriction is configured, so no drop may be rendered:\n%s", rs)
	}
	if strings.Contains(rs, "ip saddr !=") {
		t.Fatalf("unexpected source drop with no restriction configured:\n%s", rs)
	}
}

func TestBuildRulesetAlwaysCreatesJailSet(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	m := NewManager(s, nil, 8080, slog.Default())
	m.SetManagementCIDRs([]string{"192.168.1.0/24"})
	rs := m.BuildRuleset()
	if rs == "" {
		t.Fatal("the ruleset must exist even with no per-VM rules")
	}
	for _, want := range []string{
		"set jail_blacklist",
		"ip saddr @jail_blacklist drop",
		"set jail_blacklist_web",
		"ip saddr @jail_blacklist_web tcp dport 8080 drop",
		"policy accept;",
	} {
		if !strings.Contains(rs, want) {
			t.Fatalf("ruleset missing %q:\n%s", want, rs)
		}
	}
}

func TestBuildRulesetManagementCIDRsIncludeClusterAndProxy(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(NewStore(dir), nil, 8080, slog.Default())
	// The proxy is a /32 inside the LAN /24; auto-merge keeps nft happy with
	// the overlap while still listing the explicit proxy address.
	m.SetManagementCIDRs([]string{"192.168.1.0/24", "192.168.1.8/32"})
	m.SetManagementRestriction([]string{"10.20.30.0/24"})
	rs := m.BuildRuleset()
	for _, want := range []string{"auto-merge", "192.168.1.8/32", "10.20.30.0/24"} {
		if !strings.Contains(rs, want) {
			t.Fatalf("management set missing %q:\n%s", want, rs)
		}
	}
}

// TestBuildRulesetTrustedCIDRsAloneDoNotRestrict: server.trusted_cidrs is
// about trusting a reverse proxy, not about narrowing access. On its own it
// must not emit the management drop.
func TestBuildRulesetTrustedCIDRsAloneDoNotRestrict(t *testing.T) {
	m := NewManager(NewStore(t.TempDir()), nil, 8080, slog.Default())
	m.SetManagementCIDRs([]string{"10.0.0.0/8"})
	if rs := m.BuildRuleset(); strings.Contains(rs, "@mgmt") {
		t.Fatalf("trusted proxy CIDRs must not restrict the management ports:\n%s", rs)
	}
}

func TestBuildRulesetSkipsPendingForward(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	_ = s.Set(VMFirewall{
		VMID: "vm-off",
		Forwards: []Forward{
			{ID: "f1", Proto: "tcp", HostPort: 8080, GuestPort: 80},
		},
	})
	// Resolver returns "" (VM off) -> forward must be skipped.
	m := NewManager(s, func(id string) string { return "" }, 8080, slog.Default())
	rs := m.BuildRuleset()
	if strings.Contains(rs, "dnat to") {
		t.Fatalf("forward with no IP should not emit a dnat rule:\n%s", rs)
	}
}

func TestStorePersists(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	fw := VMFirewall{
		VMID:     "vm1",
		Rules:    []Rule{{ID: "r1", Proto: "tcp", Port: 8080, Action: "drop"}},
		Forwards: []Forward{{ID: "f1", Proto: "tcp", HostPort: 8080, GuestPort: 80}},
	}
	if err := s.Set(fw); err != nil {
		t.Fatal(err)
	}
	// Reload from disk.
	s2 := NewStore(dir)
	if err := s2.Load(); err != nil {
		t.Fatal(err)
	}
	got := s2.Get("vm1")
	if len(got.Rules) != 1 || len(got.Forwards) != 1 {
		t.Fatalf("reloaded rules mismatch: %+v", got)
	}
}

func TestStoreEmptyDeletes(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	_ = s.Set(VMFirewall{VMID: "vm1", Rules: []Rule{{ID: "r1", Proto: "tcp", Port: 80, Action: "allow"}}})
	if err := s.Set(VMFirewall{VMID: "vm1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "firewall.json")); err != nil {
		t.Fatal("firewall.json should still exist after clearing a VM's rules")
	}
	if got := s.Get("vm1"); len(got.Rules) != 0 {
		t.Fatalf("expected empty rules after delete, got %+v", got)
	}
}

// TestBuildRulesetRendersJailBans pins the fix for a silent security
// regression: every Apply recreates the table (delete + create), so a rebuild
// used to leave jail_blacklist EMPTY while netguard still listed the IPs as
// banned — changing any firewall rule or bridge un-banned every attacker.
func TestBuildRulesetRendersJailBans(t *testing.T) {
	m := NewManager(NewStore(t.TempDir()), nil, 8080, slog.Default())
	m.SetJailBans(func() []string {
		return []string{"198.51.100.7 timeout 300s", "203.0.113.9 timeout 60s"}
	})
	rs := m.BuildRuleset()
	for _, want := range []string{
		"set jail_blacklist",
		"198.51.100.7 timeout 300s",
		"203.0.113.9 timeout 60s",
		"ip saddr @jail_blacklist drop",
	} {
		if !strings.Contains(rs, want) {
			t.Fatalf("ruleset missing %q:\n%s", want, rs)
		}
	}
}

// TestBuildRulesetNoJailBansRendersEmptySet: a nil provider (no netguard) must
// still produce a valid empty timeout set.
func TestBuildRulesetNoJailBansRendersEmptySet(t *testing.T) {
	rs := NewManager(NewStore(t.TempDir()), nil, 8080, slog.Default()).BuildRuleset()
	if !strings.Contains(rs, "set jail_blacklist") || strings.Contains(rs, "elements = {") {
		t.Fatalf("expected an empty jail_blacklist set:\n%s", rs)
	}
}
