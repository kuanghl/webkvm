package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerSystemRoutes owns the /api/system routes.
func registerSystemRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/system", func(r chi.Router) {
		r.Get("/cert", h.SystemCert)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			r.Get("/status", h.SystemStatus)
			r.Get("/logs", h.SystemLogs)
			r.Post("/restart", h.SystemRestart)
			r.Post("/apply-restart", h.ApplyRestartSettings)
			r.Post("/update", h.SystemUpdate)
			r.Post("/backup", h.SystemBackup)
			r.Get("/backups", h.SystemListBackups)
		})
	})
}
