package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerHelperScriptRoutes owns the /api/helper-scripts routes.
func registerHelperScriptRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/helper-scripts", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/", h.ListHelperScripts)
		r.Post("/refresh", h.RefreshHelperScripts)
		r.Get("/{slug}/provision", h.GetHelperScriptProvision)
	})
}
