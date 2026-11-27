package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerTemplateRoutes owns the /api/templates routes.
func registerTemplateRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/templates", func(r chi.Router) {
		r.Get("/", h.ListTemplates)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/{id}/instantiate", h.InstantiateTemplate)
		})
	})
}
