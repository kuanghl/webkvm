package api

import (
	"github.com/go-chi/chi/v5"
)

// registerPushRoutes owns the /api/push routes.
func registerPushRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/push", func(r chi.Router) {
		r.Get("/vapid-key", h.GetWebPushKey)
		r.Post("/subscribe", h.SubscribeWebPush)
		r.Delete("/subscribe", h.UnsubscribeWebPush)
		r.Post("/test", h.TestWebPush)
	})
}
