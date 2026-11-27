package firewall

import (
	"context"
	"errors"
	"strings"
	"testing"

	"webkvm/internal/sysutil"
)

// The nft invocations used to fork directly: the check/apply ordering (which is
// the whole safety property of the ruleset transaction) could only be tested
// against a live kernel. The runner seam makes it assertable.
func TestApplyRulesetChecksBeforeApplying(t *testing.T) {
	old := hostRunner
	t.Cleanup(func() { SetRunner(old) })

	var calls [][]string
	SetRunner(&sysutil.MockCommandRunner{
		Handler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			return nil, nil
		},
	})

	m := NewManager(NewStore(t.TempDir()), nil, 8080, nil)
	if err := m.applyRuleset("table ip webkvm {}\n"); err != nil {
		t.Fatalf("applyRuleset: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("want check+apply, got %v", calls)
	}
	if calls[0][1] != "-c" {
		t.Fatalf("first call must be the syntax check, got %v", calls[0])
	}
	if calls[1][1] != "-f" {
		t.Fatalf("second call must be the apply, got %v", calls[1])
	}
}

// A rejected ruleset must never reach the kernel: no second nft call.
func TestApplyRulesetAbortsWhenCheckFails(t *testing.T) {
	old := hostRunner
	t.Cleanup(func() { SetRunner(old) })

	var calls int
	SetRunner(&sysutil.MockCommandRunner{
		Handler: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			calls++
			return []byte("syntax error"), errors.New("exit status 1")
		},
	})

	m := NewManager(NewStore(t.TempDir()), nil, 8080, nil)
	err := m.applyRuleset("bogus\n")
	if err == nil || !strings.Contains(err.Error(), "nft check failed") {
		t.Fatalf("want a check failure, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("the apply must not run after a failed check (calls=%d)", calls)
	}
}
