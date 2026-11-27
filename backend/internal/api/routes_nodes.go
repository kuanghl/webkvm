package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerNodeRoutes owns the /api/nodes routes.
func registerNodeRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/nodes", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/", h.ListNodes)
		r.Get("/summary", h.GetClusterSummary)
		r.Post("/ping-all", h.PingAllNodes)
		r.Post("/test", h.TestNodeConnection)
		r.Get("/install-script", h.GetNodeDependencyInstaller)
		r.Post("/install", h.InstallNodeDependencies)
		r.Get("/{id}/incus-inventory", h.GetNodeIncusInventory)
		r.Get("/{id}", h.GetNode)
		r.Post("/{id}/ping", h.PingNode)
		r.Post("/{id}/drain", h.DrainNode)
		r.Post("/{id}/undrain", h.UndrainNode)
		r.Get("/{id}/drain-plan", h.GetNodeDrainPlan)
		r.Post("/{id}/evacuate", h.EvacuateNode)
		r.Get("/{id}/evacuate", h.GetNodeEvacuation)
		r.Post("/{id}/evacuate/cancel", h.CancelNodeEvacuation)
		r.Group(func(r chi.Router) {
			r.Post("/", h.CreateNode)
			r.Put("/{id}", h.UpdateNode)
			r.Delete("/{id}", h.DeleteNode)
		})
	})
}
