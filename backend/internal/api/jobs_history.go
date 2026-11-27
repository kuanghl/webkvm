package api

import (
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/go-chi/chi/v5"

	"webkvm/internal/models"
)

// Task history and per-task logs live in the Handler's job registry
// (jobs_registry.go): terminal jobs are appended to <dataDir>/jobs-history.json
// (capped, deduped by job ID) so finished work survives a WebKVM restart, and
// every job accumulates a bounded log line ring for the "download task log"
// endpoint. A registry built without a data dir keeps memory-only behavior.

// GetJobHistory returns the persisted terminal jobs, newest first,
// owner-filtered like ListJobs. GET /api/jobs/history?limit=N
func (h *Handler) GetJobHistory(w http.ResponseWriter, r *http.Request) {
	all := h.jobsRegistry().historySnapshot()
	out := make([]models.DownloadJob, 0, len(all))
	for _, j := range all {
		if j.Owner != "" && !h.isJobOwnerOrAdmin(r, j.Owner) {
			continue
		}
		out = append(out, j)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].UpdatedAt > out[k].UpdatedAt })
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n := parseLimit(v); n > 0 && n <= jobHistoryCap {
			limit = n
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	jsonResp(w, http.StatusOK, map[string]any{"jobs": out})
}

func parseLimit(v string) int {
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
		if n > 1_000_000 {
			return 0
		}
	}
	return n
}

// GetJobLog serves a job's accumulated log lines as plain text, so an
// operator can pull a task trace without the UI. Owner or admin only.
// GET /api/jobs/{id}/log
func (h *Handler) GetJobLog(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	job, ok := h.jobsRegistry().get(id)
	if !ok {
		// Fall back to the persisted history: a restarted server no
		// longer has the job in memory.
		for _, j := range h.jobsRegistry().historySnapshot() {
			if j.ID == id {
				job, ok = j, true
				break
			}
		}
	}
	if !ok {
		jsonErr(w, http.StatusNotFound, "job not found")
		return
	}
	if job.Owner != "" && !h.isJobOwnerOrAdmin(r, job.Owner) {
		jsonErr(w, http.StatusNotFound, "job not found")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	for _, line := range job.Logs {
		fmt.Fprintf(w, "%d %s\n", line.Ts, line.Msg)
	}
}

// GetJobStats summarizes job activity for the dashboard: live in-memory
// state plus the 24h window from the persisted history.
// GET /api/jobs/stats
func (h *Handler) GetJobStats(w http.ResponseWriter, r *http.Request) {
	running, done24, failed24 := 0, 0, 0
	cutoff := time.Now().Add(-24 * time.Hour).Unix()
	live := h.jobsRegistry().list()
	for _, j := range live {
		switch j.Status {
		case "running", "queued":
			running++
		case "done", "completed":
			if !isEvacuateJob(j) && j.UpdatedAt >= cutoff {
				done24++
			}
		case "error":
			if !isEvacuateJob(j) && j.UpdatedAt >= cutoff {
				failed24++
			}
		}
	}
	seen := map[string]bool{}
	for _, j := range live {
		seen[j.ID] = true
	}
	for _, j := range h.jobsRegistry().historySnapshot() {
		if seen[j.ID] {
			continue
		}
		if j.Owner != "" && !h.isJobOwnerOrAdmin(r, j.Owner) {
			continue
		}
		switch j.Status {
		case "done", "completed":
			if !isEvacuateJob(j) && j.UpdatedAt >= cutoff {
				done24++
			}
		case "error":
			if !isEvacuateJob(j) && j.UpdatedAt >= cutoff {
				failed24++
			}
		}
	}
	jsonResp(w, http.StatusOK, map[string]any{
		"running":     running,
		"done_24h":    done24,
		"failed_24h":  failed24,
		"evacuations": h.evacuateCount24(cutoff),
	})
}

// isEvacuateJob reports whether a job is a node evacuation, which is
// counted separately by the stats endpoint.
func isEvacuateJob(j models.DownloadJob) bool {
	return len(j.Name) > 9 && j.Name[:9] == "evacuate:"
}

// evacuateCount24 counts evacuation jobs (name prefix "evacuate:") in the
// 24h window across memory and history.
func (h *Handler) evacuateCount24(cutoff int64) int {
	count := func(j models.DownloadJob) bool {
		return isEvacuateJob(j) && j.UpdatedAt >= cutoff &&
			(j.Status == "done" || j.Status == "completed" || j.Status == "error")
	}
	seen := map[string]bool{}
	n := 0
	for _, j := range h.jobsRegistry().list() {
		seen[j.ID] = true
		if count(j) {
			n++
		}
	}
	for _, j := range h.jobsRegistry().historySnapshot() {
		if !seen[j.ID] && count(j) {
			n++
		}
	}
	return n
}
