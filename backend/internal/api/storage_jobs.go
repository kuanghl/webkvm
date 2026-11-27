package api

import (
	"io"
	"net/http"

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
