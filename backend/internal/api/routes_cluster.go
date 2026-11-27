package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerClusterRoutes owns the /api/cluster routes.
func registerClusterRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/cluster", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/members", h.GetIncusClusterMembers)
	})
}
