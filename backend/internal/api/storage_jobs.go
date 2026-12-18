package api

import (
	"errors"
	"io"
	"net/http"
	"sync"

	"github.com/go-chi/chi/v5"

	"webkvm/internal/models"
)

// progressReportingWriter wraps dst and reports the cumulative number of
// bytes written via report(n). It lets long-running downloads surface live
// progress to the job tracker instead of jumping from 0% to 100%.
type progressReportingWriter struct {
	w       io.Writer
	total   int64
	written int64
	report  func(n int64)
}

func (p *progressReportingWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.written += int64(n)
	if n > 0 {
		p.report(p.written)
	}
	return n, err
}

func (h *Handler) GetDownloadJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	job, ok := h.jobsRegistry().get(id)
	if !ok {
		jsonErr(w, http.StatusNotFound, "job not found")
		return
	}
	if job.Owner != "" && !h.isJobOwnerOrAdmin(r, job.Owner) {
		jsonErr(w, http.StatusNotFound, "job not found")
		return
	}
	jsonResp(w, http.StatusOK, job)
}

func (h *Handler) ListJobs(w http.ResponseWriter, r *http.Request) {
	out := make([]models.DownloadJob, 0)
	for _, j := range h.jobsRegistry().list() {
		if j.Owner != "" && !h.isJobOwnerOrAdmin(r, j.Owner) {
			continue
		}
		out = append(out, j)
	}
	jsonResp(w, http.StatusOK, map[string]any{"jobs": out})
}

func (h *Handler) isJobOwnerOrAdmin(r *http.Request, owner string) bool {
	if r.Header.Get("X-Role") == models.RoleAdmin {
		return true
	}
	return r.Header.Get("X-User") == owner
}

// ---- Pause / resume / cancel for in-flight downloads ----
//
// A download is a single io.Copy over the response body, so pausing is a
// reader that blocks before each Read and cancelling is closing the body
// to break a read already in flight. No partial range resume: the file is
// deleted on cancel.
var errDownloadCancelled = errors.New("download cancelled")

type downloadControl struct {
	mu        sync.Mutex
	cond      *sync.Cond
	paused    bool
	cancelled bool
	closer    io.Closer
}

var (
	dlMu       sync.Mutex
	dlControls = map[string]*downloadControl{}
)

func registerDownloadControl(id string) *downloadControl {
	c := &downloadControl{}
	c.cond = sync.NewCond(&c.mu)
	dlMu.Lock()
	dlControls[id] = c
	dlMu.Unlock()
	return c
}

func getDownloadControl(id string) *downloadControl {
	dlMu.Lock()
	defer dlMu.Unlock()
	return dlControls[id]
}

func dropDownloadControl(id string) {
	dlMu.Lock()
	delete(dlControls, id)
	dlMu.Unlock()
}

func (c *downloadControl) setCloser(cl io.Closer) {
	c.mu.Lock()
	c.closer = cl
	c.mu.Unlock()
}

func (c *downloadControl) aborted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cancelled
}

func (c *downloadControl) wait() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.paused && !c.cancelled {
		c.cond.Wait()
	}
	if c.cancelled {
		return errDownloadCancelled
	}
	return nil
}

func (c *downloadControl) pause() {
	c.mu.Lock()
	c.paused = true
	c.mu.Unlock()
}

func (c *downloadControl) resume() {
	c.mu.Lock()
	c.paused = false
	c.cond.Broadcast()
	c.mu.Unlock()
}

func (c *downloadControl) cancel() {
	c.mu.Lock()
	c.cancelled = true
	c.paused = false
	cl := c.closer
	c.cond.Broadcast()
	c.mu.Unlock()
	if cl != nil {
		_ = cl.Close()
	}
}

func (h *Handler) jobForControl(w http.ResponseWriter, r *http.Request) (string, *downloadControl, bool) {
	id := chi.URLParam(r, "id")
	job, ok := h.jobsRegistry().get(id)
	if !ok || (job.Owner != "" && !h.isJobOwnerOrAdmin(r, job.Owner)) {
		jsonErr(w, http.StatusNotFound, "job not found")
		return "", nil, false
	}
	ctl := getDownloadControl(id)
	if ctl == nil {
		jsonErr(w, http.StatusConflict, "this job cannot be paused or cancelled")
		return "", nil, false
	}
	return id, ctl, true
}

// PauseDownloadJob handles POST /api/storage/jobs/{id}/pause.
func (h *Handler) PauseDownloadJob(w http.ResponseWriter, r *http.Request) {
	id, ctl, ok := h.jobForControl(w, r)
	if !ok {
		return
	}
	ctl.pause()
	h.jobsRegistry().setStatus(id, "paused", "Paused")
	jsonResp(w, http.StatusOK, map[string]string{"status": "paused"})
}

// ResumeDownloadJob handles POST /api/storage/jobs/{id}/resume.
func (h *Handler) ResumeDownloadJob(w http.ResponseWriter, r *http.Request) {
	id, ctl, ok := h.jobForControl(w, r)
	if !ok {
		return
	}
	ctl.resume()
	h.jobsRegistry().setStatus(id, "downloading", "")
	jsonResp(w, http.StatusOK, map[string]string{"status": "downloading"})
}

// CancelDownloadJob handles POST /api/storage/jobs/{id}/cancel. The copy
// loop removes the partial file and leaves the job in "cancelled".
func (h *Handler) CancelDownloadJob(w http.ResponseWriter, r *http.Request) {
	id, ctl, ok := h.jobForControl(w, r)
	if !ok {
		return
	}
	ctl.cancel()
	h.jobsRegistry().setStatus(id, "cancelling", "Cancelling")
	jsonResp(w, http.StatusAccepted, map[string]string{"status": "cancelling"})
}
