package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerFirewallHostRoutes owns the /api/firewall/host routes.
func registerFirewallHostRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/firewall/host", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			r.Get("/", h.GetHostFirewall)
			r.Post("/preview", h.PreviewHostFirewall)
			r.Post("/apply", h.ApplyHostFirewall)
			r.Post("/confirm", h.ConfirmHostFirewall)
			r.Post("/rollback", h.RollbackHostFirewall)
			r.Get("/export", h.ExportHostFirewall)
			r.Post("/import", h.ImportHostFirewall)
		})
	})
}
