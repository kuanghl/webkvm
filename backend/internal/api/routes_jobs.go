package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerJobRoutes owns the /api/jobs routes.
func registerJobRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/jobs", func(r chi.Router) {
		r.Use(auth.RequireAtLeast("viewer"))
		r.Get("/", h.ListJobs)
		r.Get("/stats", h.GetJobStats)
		r.Get("/history", h.GetJobHistory)
		r.Get("/{id}/log", h.GetJobLog)
		r.Get("/{id}", h.GetDownloadJob)
	})
}
