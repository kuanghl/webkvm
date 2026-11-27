package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerIncusRoutes owns the /api/incus routes.
func registerIncusRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/incus", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/healing", h.GetIncusHealing)
		r.Put("/healing", h.UpdateIncusHealing)
	})
}
