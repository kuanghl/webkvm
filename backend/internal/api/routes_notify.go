package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerNotifyRoutes owns the /api/notify routes.
func registerNotifyRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/notify", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/config", h.GetNotifyConfig)
		r.Get("/events", h.ListNotifyEvents)
		r.Group(func(r chi.Router) {
			r.Put("/config", h.UpdateNotifyConfig)
			r.Post("/test", h.TestNotify)
		})
	})
}
