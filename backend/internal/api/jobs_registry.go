package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"webkvm/internal/models"
	"webkvm/internal/safego"
)

// jobRegistry owns the async job table: the live map, the terminal-job history,
// the notification hook and the SSE publisher.
//
// It used to be package-level state (a map, a mutex, a history path and three
// `Set*` installers in main). That made two Handlers in one process share their
// jobs and forced every test to install a global and remember to uninstall it.
// The registry now belongs to the Handler, so a test gets a fresh one for free.
type jobRegistry struct {
	mu   sync.RWMutex
	jobs map[string]*models.DownloadJob

	notifierMu sync.RWMutex
	notifier   func(owner, name, status, detail string)

	sinkMu  sync.RWMutex
	sink    func(models.DownloadJob)
	lastPub sync.Map

	hist *jobHistory
}

func newJobRegistry(dataDir string) *jobRegistry {
	return &jobRegistry{
		jobs: make(map[string]*models.DownloadJob),
		hist: newJobHistory(dataDir),
	}
}

// jobsRegistry returns this Handler's job table, creating an in-memory one on
// first use. Production wires it in newHandler (with the data dir, so history
// persists); a Handler built by hand in a test still gets its own table instead
// of a nil dereference.
func (h *Handler) jobsRegistry() *jobRegistry {
	if h.jobs != nil {
		return h.jobs
	}
	sharedInitMu.Lock()
	defer sharedInitMu.Unlock()
	if h.jobs == nil {
		h.jobs = newJobRegistry("")
	}
	return h.jobs
}

// SetNotifier installs the terminal-state hook (browser push). nil disables it.
func (r *jobRegistry) setNotifier(fn func(owner, name, status, detail string)) {
	r.notifierMu.Lock()
	r.notifier = fn
	r.notifierMu.Unlock()
}

// setSink installs the SSE publisher.
func (r *jobRegistry) setSink(fn func(models.DownloadJob)) {
	r.sinkMu.Lock()
	r.sink = fn
	r.sinkMu.Unlock()
}

func (r *jobRegistry) notifyDone(owner, name, status, detail string) {
	if owner == "" {
		return
	}
	r.notifierMu.RLock()
	fn := r.notifier
	r.notifierMu.RUnlock()
	if fn != nil {
		fn(owner, name, status, detail)
	}
}

// jobPublishInterval throttles progress frames per job. A terminal status is
// always published; intermediate ones at most this often, matching the 300 ms
// rhythm the transfer stream already uses.
const jobPublishInterval = 500 * time.Millisecond

// Job GC policy: finished jobs older than jobTTL are purged by the sweeper.
// queued/running jobs are never purged, no matter how old they get.
const (
	jobTTL           = 24 * time.Hour
	jobSweepInterval = 5 * time.Minute
)

// publish emits one job snapshot, throttled unless it is terminal.
func (r *jobRegistry) publish(j models.DownloadJob) {
	if j.ID == "" {
		return
	}
	r.sinkMu.RLock()
	sink := r.sink
	r.sinkMu.RUnlock()
	if sink == nil {
		return
	}
	terminal := jobStatusTerminal(j.Status)
	if !terminal {
		if last, ok := r.lastPub.Load(j.ID); ok {
			if t, ok := last.(time.Time); ok && time.Since(t) < jobPublishInterval {
				return
			}
		}
	}
	if terminal {
		r.lastPub.Delete(j.ID)
	} else {
		r.lastPub.Store(j.ID, time.Now())
	}
	sink(j)
}

// codeOf returns the error's machine-readable code if it carries one.
func codeOf(err error) string {
	type coder interface{ Code() string }
	if ce, ok := err.(coder); ok && ce.Code() != "" {
		return ce.Code()
	}
	return ""
}

func jobStatusTerminal(status string) bool {
	return status == "completed" || status == "done" || status == "error" || status == "cancelled"
}

func (r *jobRegistry) store(j *models.DownloadJob) {
	r.mu.Lock()
	j.UpdatedAt = time.Now().Unix()
	r.jobs[j.ID] = j
	snap := *j
	r.mu.Unlock()
	r.publish(snap)
}

func (r *jobRegistry) get(id string) (models.DownloadJob, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	j, ok := r.jobs[id]
	if !ok {
		return models.DownloadJob{}, false
	}
	return *j, true
}

// list returns every job, newest update last (callers sort/filter).
func (r *jobRegistry) list() []models.DownloadJob {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]models.DownloadJob, 0, len(r.jobs))
	for _, j := range r.jobs {
		out = append(out, *j)
	}
	return out
}

// update records a job's progress. The text is filed as the error only when the
// status says the job failed, and as commentary otherwise: routing every string
// into Error left successful jobs looking broken to anything reading that field.
func (r *jobRegistry) update(id string, progress float64, status, text string) {
	r.updateFull(id, progress, status, text, 0, 0, 0, 0)
}

// updateError records a failed job together with a stable error code.
func (r *jobRegistry) updateError(id, code, text string) {
	r.updateErrorAtProgress(id, code, text, -1)
}

func (r *jobRegistry) updateErrorAtProgress(id, code, text string, progress float64) {
	var owner, name string
	var snap models.DownloadJob
	notify := false
	found := false
	r.mu.Lock()
	if j, ok := r.jobs[id]; ok {
		wasTerminal := jobStatusTerminal(j.Status)
		j.Status = "error"
		j.Error = text
		j.ErrorCode = code
		appendJobLog(j, text)
		if progress >= 0 {
			j.Progress = progress
		}
		j.UpdatedAt = time.Now().Unix()
		notify = !wasTerminal
		owner, name = j.Owner, j.Name
		snap = *j
		found = true
		if notify {
			snapshot := *j
			go r.recordHistory(snapshot)
		}
	}
	r.mu.Unlock()
	if found {
		r.publish(snap)
	}
	if notify {
		r.notifyDone(owner, name, "error", text)
	}
}

func (r *jobRegistry) updateFull(id string, progress float64, status, text string, bytesDone, bytesTotal, speedBps, etaSeconds int64) {
	var owner, name string
	var snap models.DownloadJob
	notify := false
	found := false
	r.mu.Lock()
	if j, ok := r.jobs[id]; ok {
		wasTerminal := jobStatusTerminal(j.Status)
		j.Progress = progress
		j.Status = status
		if status == "error" {
			j.Error = text
		} else {
			j.Message = text
			// A retry that succeeds must not keep displaying the failure that
			// preceded it.
			j.Error = ""
		}
		appendJobLog(j, text)
		j.UpdatedAt = time.Now().Unix()
		if bytesDone > 0 || bytesTotal > 0 {
			j.BytesDone = bytesDone
			j.BytesTotal = bytesTotal
		}
		if speedBps > 0 {
			j.SpeedBps = speedBps
		}
		if etaSeconds >= 0 {
			j.ETASeconds = etaSeconds
		}
		terminal := jobStatusTerminal(status)
		notify = terminal && !wasTerminal
		owner, name = j.Owner, j.Name
		snap = *j
		found = true
		if notify {
			snapshot := *j
			go r.recordHistory(snapshot)
		}
	}
	r.mu.Unlock()
	if found {
		r.publish(snap)
	}
	if notify {
		r.notifyDone(owner, name, status, text)
	}
}

// setStatus changes only the status/message of a job, preserving the
// progress and byte counters of a paused or cancelled transfer.
func (r *jobRegistry) setStatus(id, status, text string) {
	var snap models.DownloadJob
	found := false
	r.mu.Lock()
	if j, ok := r.jobs[id]; ok {
		j.Status = status
		j.Message = text
		j.UpdatedAt = time.Now().Unix()
		snap = *j
		found = true
	}
	r.mu.Unlock()
	if found {
		r.publish(snap)
	}
}

// setResult stores the partial result of a job that is about to fail, so a
// polling client can still see what the backend reported before the error.
func (r *jobRegistry) setResult(id string, res any) {
	var snap models.DownloadJob
	found := false
	r.mu.Lock()
	if j, ok := r.jobs[id]; ok {
		j.Result = res
		j.UpdatedAt = time.Now().Unix()
		snap = *j
		found = true
	}
	r.mu.Unlock()
	if found {
		r.publish(snap)
	}
}

// addLog appends a progress line to a running job's log ring. Used by
// background loops (e.g. evacuation) that publish outside update().
func (r *jobRegistry) addLog(id, text string) {
	if id == "" || text == "" {
		return
	}
	var snap models.DownloadJob
	found := false
	r.mu.Lock()
	if j, ok := r.jobs[id]; ok {
		appendJobLog(j, text)
		j.UpdatedAt = time.Now().Unix()
		snap = *j
		found = true
	}
	r.mu.Unlock()
	if found {
		// A log line is progress: the drawer should move even when the caller
		// has no percentage to report.
		r.publish(snap)
	}
}

// prune removes jobs that reached a terminal state more than ttl ago.
// queued/running jobs are never touched.
func (r *jobRegistry) prune(now time.Time, ttl time.Duration) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	cutoff := now.Add(-ttl).Unix()
	n := 0
	for id, j := range r.jobs {
		// Two terminal-status conventions coexist: download/appliance jobs use
		// "completed", while submitJob (clone/snapshot/deploy/probe) uses
		// "done". Purging only completed/error leaked every "done" job forever.
		if jobStatusTerminal(j.Status) && j.UpdatedAt > 0 && j.UpdatedAt <= cutoff {
			delete(r.jobs, id)
			n++
		}
	}
	return n
}

// startSweeper prunes finished jobs on a ticker until ctx is cancelled.
func (r *jobRegistry) startSweeper(ctx context.Context, interval, ttl time.Duration, log func(msg string, args ...any)) {
	go func() {
		defer safego.Recover("job_sweeper")
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if n := r.prune(time.Now(), ttl); n > 0 && log != nil {
					log("jobs_purged", "count", n, "ttl", ttl.String())
				}
			}
		}
	}()
}

// ---- Terminal-job history -------------------------------------------------

// jobHistory persists finished jobs so they survive a restart and the log
// endpoint still answers after the map has been swept.
type jobHistory struct {
	mu   sync.Mutex
	path string // "" disables persistence (tests)
	jobs []models.DownloadJob
}

const (
	jobLogCap      = 200 // last N log lines kept per job
	jobHistoryCap  = 200 // last N terminal jobs kept on disk
	jobHistoryTTL  = 7 * 24 * time.Hour
	jobHistoryName = "jobs-history.json"
)

func newJobHistory(dataDir string) *jobHistory {
	h := &jobHistory{}
	if dataDir == "" {
		return h
	}
	h.path = filepath.Join(dataDir, jobHistoryName)
	if data, err := os.ReadFile(h.path); err == nil {
		var recs []models.DownloadJob
		if json.Unmarshal(data, &recs) == nil {
			h.jobs = recs
		}
	}
	return h
}

// appendJobLog appends a progress line to a job's bounded log ring. Pure: the
// caller owns the job.
func appendJobLog(j *models.DownloadJob, text string) {
	if text == "" {
		return
	}
	j.Logs = append(j.Logs, models.JobLogLine{Ts: time.Now().Unix(), Msg: text})
	if len(j.Logs) > jobLogCap {
		j.Logs = j.Logs[len(j.Logs)-jobLogCap:]
	}
}

// recordHistory stores a snapshot of a terminal job, replacing any earlier
// snapshot of the same job (retries rewrite their own entry).
func (r *jobRegistry) recordHistory(j models.DownloadJob) {
	h := r.hist
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.path == "" {
		return
	}
	out := make([]models.DownloadJob, 0, len(h.jobs)+1)
	replaced := false
	for _, prev := range h.jobs {
		if prev.ID == j.ID {
			out = append(out, j)
			replaced = true
		} else {
			out = append(out, prev)
		}
	}
	if !replaced {
		out = append(out, j)
	}
	if len(out) > jobHistoryCap {
		out = out[len(out)-jobHistoryCap:]
	}
	cutoff := time.Now().Add(-jobHistoryTTL).Unix()
	kept := out[:0]
	for _, prev := range out {
		if prev.UpdatedAt >= cutoff {
			kept = append(kept, prev)
		}
	}
	h.jobs = kept
	data, err := json.Marshal(h.jobs)
	if err != nil {
		return
	}
	tmp := h.path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, h.path)
	}
}

// historySnapshot returns the persisted terminal jobs (newest first is the
// caller's job).
func (r *jobRegistry) historySnapshot() []models.DownloadJob {
	h := r.hist
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]models.DownloadJob(nil), h.jobs...)
}

// StartJobSweeper prunes finished jobs on a ticker until ctx is cancelled.
// Exported because the composition root starts it once the Handler exists.
func (h *Handler) StartJobSweeper(ctx context.Context, interval, ttl time.Duration, log func(msg string, args ...any)) {
	h.jobsRegistry().startSweeper(ctx, interval, ttl, log)
}

// count reports how many jobs are live (tests, dashboard helpers).
func (r *jobRegistry) count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.jobs)
}
