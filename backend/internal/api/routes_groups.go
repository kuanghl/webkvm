package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerGroupRoutes owns the /api/groups routes.
func registerGroupRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/groups", func(r chi.Router) {
		r.Get("/", h.ListGroups)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			r.Post("/", h.CreateGroup)
			r.Put("/{name}", h.UpdateGroup)
			r.Delete("/{name}", h.DeleteGroup)
		})
	})
}
