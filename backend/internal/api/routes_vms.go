package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerVMRoutes owns the /api/vms routes.
func registerVMRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/vms", func(r chi.Router) {
		r.Get("/", h.ListVMs)
		// Cross-fleet snapshot view (every VM's snapshots in one call,
		// vs. the per-VM /vms/{id}/snapshots below). Same visibility as
		// ListVMs — chi resolves this static segment before the /{id}
		// wildcard route, so it can't be shadowed by a VM literally
		// named "snapshots".
		r.Get("/snapshots", h.ListAllSnapshots)
		r.Get("/incus-profiles", h.ListIncusProfiles)
		r.Get("/incus-images", h.ListIncusImages)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/", h.CreateVM)
		})
		r.Route("/{id}", func(r chi.Router) {
			// ACL / Ownership gate: a caller must be admin, recorded owner,
			// or have matching AllowedGroups / AllowedTags.
			r.Use(h.requireVMOwnership)
			r.Use(h.nodeDispatch)
			h.mountVMRoutes(r, modeLocal)
		})
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/import", h.ImportVM)
			r.Post("/import-ova", h.ImportOVA)
		})
	})
}
