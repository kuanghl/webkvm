package api

import (
	"github.com/go-chi/chi/v5"

	"webkvm/internal/auth"
)

// registerTokenRoutes owns the /api/tokens routes.
func registerTokenRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/tokens", func(r chi.Router) {
		r.Use(auth.RequireAtLeast("operator"))
		r.Get("/", h.ListTokens)
		r.Post("/", h.CreateToken)
		r.Delete("/{id}", h.DeleteToken)
		r.Post("/{id}/revoke", h.RevokeToken)
	})
}
