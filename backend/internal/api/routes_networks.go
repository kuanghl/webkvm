package api

import (
	"github.com/go-chi/chi/v5"
	"net/http"
	"webkvm/internal/auth"
)

// registerNetworkRoutes owns the /api/networks routes.
func registerNetworkRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/networks", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			r.Get("/profiles", h.listNetworkProfiles)
			r.Post("/profiles", h.saveNetworkProfile)
			r.Put("/profiles/{name}", h.saveNetworkProfile)
			r.Delete("/profiles/{name}", h.deleteNetworkProfile)
		})
		r.Get("/", h.withNodeSelector(func(x *Handler) http.HandlerFunc { return x.ListNetworks }))
		r.Get("/{id}/leases", h.ListNetworkLeases)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/{id}/start", h.StartNetwork)
			r.Post("/{id}/stop", h.StopNetwork)
			r.Delete("/{id}/leases/{mac}", h.ReleaseNetworkLease)
		})
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			// Creating, configuring or deleting a network bridge is a host-level
			// mutation, so it is admin-only, mirroring /api/pools.
			r.Post("/", h.CreateNetwork)
			r.Put("/{id}", h.UpdateNetwork)
			r.Delete("/{id}", h.DeleteNetwork)
		})
	})
}
