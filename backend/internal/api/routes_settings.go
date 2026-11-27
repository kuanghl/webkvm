package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerSettingsRoutes owns the /api/settings routes.
func registerSettingsRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/settings", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/schema", h.GetSettingsSchema)
		r.Get("/", h.GetSettings)
		r.Put("/", h.SetSettings)
		r.Post("/reset", h.ResetSettings)
		r.Post("/apply-live", h.ApplyLiveSettings)
		r.Get("/jail", h.ListJailedIPs)
		r.Post("/jail/ban", h.ManualBanIP)
		r.Post("/jail/unban", h.UnbanJailedIP)
		r.Get("/jail/whitelist", h.GetJailWhitelist)
		r.Post("/jail/whitelist", h.AddJailWhitelist)
		r.Delete("/jail/whitelist", h.RemoveJailWhitelist)
		r.Get("/jail/config", h.GetJailConfig)
		r.Put("/jail/config", h.UpdateJailConfig)
		r.Post("/jail/custom", h.AddCustomJail)
		r.Delete("/jail/custom/{id}", h.DeleteCustomJail)
	})
}
