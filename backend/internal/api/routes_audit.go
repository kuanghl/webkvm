package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerAuditRoutes owns the /api/audit routes.
func registerAuditRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/audit", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/", h.ListAudit)
		r.Get("/export", h.ExportAudit)
		r.Get("/verify", h.VerifyAudit)
	})
}
