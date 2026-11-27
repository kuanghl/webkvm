package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerFirewallClusterRoutes owns the /api/firewall/cluster routes.
func registerFirewallClusterRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/firewall/cluster", func(r chi.Router) {
		r.Use(h.requireClusterHA)
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/", h.GetClusterFirewall)
		r.Post("/preview", h.PreviewClusterFirewall)
		r.Put("/", h.SaveClusterFirewall)
		r.Post("/apply", h.ApplyClusterFirewall)
		r.Post("/confirm", h.ConfirmClusterFirewall)
		r.Post("/rollback", h.RollbackClusterFirewall)
	})
}
