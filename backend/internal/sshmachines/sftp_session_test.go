package sshmachines

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The lease-aware reaper is the riskiest new logic in the registry: a
// recursive job holds one session for far longer than the idle timeout,
// and closing it mid-transfer would surface as a broken pipe inside a
// user's directory copy. These tests drive reapIdle directly because
// Acquire/Get need a dialable sshd.

func pooledRegistry() *SFTPSessionRegistry {
	return &SFTPSessionRegistry{
		sessions: map[string]*sftpSessionEntry{},
		stopGC:   make(chan struct{}),
	}
}

func staleEntry(refs int) *sftpSessionEntry {
	e := &sftpSessionEntry{}
	e.lastUsed.Store(time.Now().Add(-2 * sftpIdleTimeout).Unix())
	e.refs.Store(int64(refs))
	return e
}

func TestReapIdleClosesStaleSessions(t *testing.T) {
	r := pooledRegistry()
	r.sessions["idle"] = staleEntry(0)
	r.reapIdle()
	if len(r.sessions) != 0 {
		t.Fatalf("an idle session survived the reaper: %v", len(r.sessions))
	}
}

func TestReapIdleKeepsLeasedSessions(t *testing.T) {
	r := pooledRegistry()
	e := staleEntry(1)
	r.sessions["busy"] = e
	r.reapIdle()
	if r.sessions["busy"] == nil {
		t.Fatalf("a leased session was reaped: the reaper must honour refs")
	}
	// The refs guard is an exemption, not a permanent pin: once the job
	// releases its lease the stale session must be reaped on the next pass.
	e.refs.Store(0)
	r.reapIdle()
	if len(r.sessions) != 0 {
		t.Fatalf("the session stayed after its lease was released")
	}
	r.Stop()
}

func TestReapIdleKeepsFreshSessions(t *testing.T) {
	r := pooledRegistry()
	e := &sftpSessionEntry{}
	e.lastUsed.Store(time.Now().Unix())
	r.sessions["fresh"] = e
	r.reapIdle()
	if r.sessions["fresh"] == nil {
		t.Fatalf("a session inside the idle window was reaped")
	}
}

func TestCloseEntryIsIdempotentAndNilSafe(t *testing.T) {
	// client/conn are nil in these fixtures, so closeEntry must skip the
	// Close calls instead of panicking — the shape a unit test reaches,
	// and also the shape a half-failed dial leaves behind.
	r := pooledRegistry()
	r.sessions["m"] = &sftpSessionEntry{}
	r.closeEntry("m")
	r.closeEntry("m")
	if len(r.sessions) != 0 {
		t.Fatalf("closeEntry left the entry in the map")
	}
	r.Close("absent")
	r.CloseAll()
}

func TestStopIsIdempotent(t *testing.T) {
	r := NewSFTPSessionRegistry(nil)
	r.Stop()
	r.Stop() // a second Stop must not panic on the closed channel
	select {
	case <-r.stopGC:
	default:
		t.Fatalf("Stop did not signal the GC loop")
	}
}

func TestConcurrentTouchAndReapIsRaceFree(t *testing.T) {
	// The bug this guards: lastUsed used to be a plain int64 written
	// outside r.mu, which -race flagged the moment two machines were
	// polled at once.
	r := pooledRegistry()
	ids := []string{"a", "b", "c"}
	for _, id := range ids {
		r.sessions[id] = &sftpSessionEntry{}
	}
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := ids[i%len(ids)]
			r.Touch(id)
			r.reapIdle()
			r.Close(id)
			r.Touch(id)
		}(i)
	}
	wg.Wait()
	r.Stop()
}

// AcquireSSH must hold a lease for the whole sample, exactly like the SFTP
// Acquire path: the idle reaper has to leave a transport alone while a
// command is running over it, and release must be idempotent.
func TestAcquireSSHLeasesTransport(t *testing.T) {
	r := pooledRegistry()
	e := &sftpSessionEntry{client: &sftp.Client{}, ssh: &ssh.Client{}}
	e.lastUsed.Store(time.Now().Unix())
	r.sessions["m"] = e

	client, release, err := r.AcquireSSH("m", time.Second)
	if err != nil {
		t.Fatalf("AcquireSSH: %v", err)
	}
	if client != e.ssh {
		t.Fatalf("AcquireSSH returned a different transport")
	}
	if got := e.refs.Load(); got != 1 {
		t.Fatalf("refs = %d, want 1", got)
	}
	release()
	release() // idempotent
	if got := e.refs.Load(); got != 0 {
		t.Fatalf("refs after release = %d, want 0", got)
	}
	// The fixture has no real transport, so drop the record instead of
	// letting closeEntry call Close on a zero-value client.
	delete(r.sessions, "m")
	r.Stop()
}

// The built-in host card has no SSH transport; the monitor must get a typed
// "unsupported channel" answer instead of a nil client.
func TestAcquireSSHRejectsMissingTransport(t *testing.T) {
	r := pooledRegistry()
	e := &sftpSessionEntry{client: &sftp.Client{}}
	e.lastUsed.Store(time.Now().Unix())
	r.sessions["host"] = e
	if _, _, err := r.AcquireSSH("host", time.Second); !errors.Is(err, ErrNoSSHSession) {
		t.Fatalf("err = %v, want ErrNoSSHSession", err)
	}
	if got := e.refs.Load(); got != 0 {
		t.Fatalf("refs = %d, want no lease without a transport", got)
	}
	delete(r.sessions, "host")
	r.Stop()
}

// DropIdle is the monitor's escape hatch: it replaces a dead sample transport
// but never closes one a transfer is leasing.
func TestDropIdleHonoursLeases(t *testing.T) {
	r := pooledRegistry()
	e := &sftpSessionEntry{}
	e.lastUsed.Store(time.Now().Unix())
	e.refs.Store(1)
	r.sessions["m"] = e

	r.DropIdle("m")
	if r.sessions["m"] == nil {
		t.Fatal("a leased session was dropped by the monitor")
	}
	e.refs.Store(0)
	r.DropIdle("m")
	if r.sessions["m"] != nil {
		t.Fatal("an idle dead session survived DropIdle")
	}
	r.Stop()
}
