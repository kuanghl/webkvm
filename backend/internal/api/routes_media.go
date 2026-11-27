package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerMediaRoutes owns the /api/media routes.
func registerMediaRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/media", func(r chi.Router) {
		r.Get("/", h.ListMedia)
		r.Get("/{id}/raw", h.GetMediaRaw)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/upload", h.UploadMedia)
			r.Delete("/{id}", h.DeleteMedia)
			r.Post("/apply-usage", h.ApplyMediaUsage)
		})
	})
}
