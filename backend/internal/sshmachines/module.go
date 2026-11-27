package sshmachines

import (
	"time"

	"webkvm/internal/events"
)

// Module is the SSH-machines subsystem as one object: the registry of machines
// and secrets, the pooled SFTP sessions, the transfer jobs and the resource
// monitor. The API layer used to build the three pieces itself and reach into
// each one; construction and shutdown order now live here, next to the code
// that owns them.
type Module struct {
	Store     *Store
	Sessions  *SFTPSessionRegistry
	Transfers *TransferManager
	Monitor   *Monitor
}

// NewModule builds the subsystem for one data directory. hub may be nil (tests
// and builds without SSE): transfer progress is simply not published.
func NewModule(store *Store, hub *events.Hub, dataDir string) *Module {
	sessions := NewSFTPSessionRegistry(store)
	return &Module{
		Store:     store,
		Sessions:  sessions,
		Transfers: NewTransferManager(store, sessions, hub, dataDir),
		Monitor:   NewMonitor(),
	}
}

// Startup runs the one-shot housekeeping that must happen before the first
// request is served. It returns how many orphan staging files were removed; a
// failure is never fatal (those directories are only staging areas).
//
// Sweeping belongs here and not on shutdown: CancelAll only flips statuses, so
// a worker can still be writing when Close returns, and deleting underneath it
// would corrupt a tree nobody is serving anyway.
func (m *Module) Startup() (int, error) {
	if m == nil || m.Transfers == nil {
		return 0, nil
	}
	return m.Transfers.SweepOrphans()
}

// Close releases the background workers and pooled sessions. Safe to call more
// than once.
//
// The order matters: cancel first, then wait for the workers to return, and
// only then close the pooled sessions. A worker queued on the semaphore notices
// the cancel only when it finally runs — and if the registry were already
// closed, that run would dial a fresh session that nothing closes anymore.
// Closing the registry after the wait also unwedges any worker stuck on a dead
// socket: its read errors out and the worker returns.
func (m *Module) Close() {
	if m == nil {
		return
	}
	if m.Transfers != nil {
		m.Transfers.CancelAll()
	}
	if m.Sessions != nil {
		m.Sessions.Stop()
	}
	if m.Transfers != nil {
		// Bounded: a worker wedged past the deadline dies with the process,
		// and SweepOrphans picks up anything it stranded.
		_ = m.Transfers.WaitAll(10 * time.Second)
	}
	if m.Sessions != nil {
		m.Sessions.CloseAll()
	}
	if m.Transfers != nil {
		// Batches nobody ever armed for are not owned by any worker, so they
		// can go here rather than waiting for the next startup sweep — a
		// stopped service should not sit on someone's upload for days.
		// Claimed ones are not in that set: their job removes its own
		// directory when it settles.
		m.Transfers.DropStagedUploads()
	}
}
