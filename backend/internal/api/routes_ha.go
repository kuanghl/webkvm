package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerHARoutes owns the /api/ha routes.
func registerHARoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/ha", func(r chi.Router) {
		r.Use(h.requireClusterHA)
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/readiness", h.GetHAReadiness)
		r.Post("/fence-pve/verify", h.VerifyFencePVE)
		r.Get("/vm-migration", h.GetHAVMMigration)
		r.Post("/fencing/test", h.TestHAFencing)
		r.Get("/fencing/evidence", h.GetHAFencingEvidence)
		r.Post("/nodes/{name}/standby", h.StandbyHANode)
		r.Post("/nodes/{name}/unstandby", h.UnstandbyHANode)
		h.mountHAWorkloads(r)
	})
}
