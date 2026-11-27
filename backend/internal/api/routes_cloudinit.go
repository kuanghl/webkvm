package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerCloudInitRoutes owns the /api/cloudinit routes.
func registerCloudInitRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/cloudinit", func(r chi.Router) {
		r.Use(auth.RequireAtLeast("viewer"))
		r.Get("/snippets", h.ListCloudInitSnippets)
		r.Get("/snippets/{id}", h.GetCloudInitSnippet)
		r.Post("/preview", h.PreviewCloudInit)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/snippets", h.CreateCloudInitSnippet)
			r.Put("/snippets/{id}", h.UpdateCloudInitSnippet)
			r.Delete("/snippets/{id}", h.DeleteCloudInitSnippet)
		})
	})
}
