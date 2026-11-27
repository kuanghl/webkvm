package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerApplianceRoutes owns the /api/appliances routes.
func registerApplianceRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/appliances", func(r chi.Router) {
		r.Get("/", h.ListAppliances)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/{id}/deploy", h.DeployAppliance)
			// Operators may inspect what a deploy will run; only admins
			// can change it (script travels in the admin PUT/POST body).
			r.Get("/{id}/provision", h.GetApplianceProvision)
		})
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			r.Post("/", h.CreateAppliance)
			r.Put("/{id}", h.UpdateAppliance)
			r.Delete("/{id}", h.DeleteAppliance)
		})
	})
}
