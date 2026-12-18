package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerHAPluginRoutes owns the /api/modules/ha routes.
func registerHAPluginRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/modules/ha", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/", h.GetHAModule)
		r.Get("/compat", h.GetHACompat)
		r.Post("/preflight", h.PreflightHAModule)
		r.Post("/install", h.InstallHAModule)
		r.Post("/verify", h.VerifyHAModule)
		r.Post("/enable", h.EnableHAModule)
		r.Put("/disable", h.DisableHAModule)
		r.Post("/disable", h.DisableHAModule)
		r.Post("/uninstall", h.UninstallHAModule)
		// Cluster formation: needs the packages, not the cluster_ha flag.
		r.Route("/cluster", func(r chi.Router) {
			r.Use(h.requireHAPackages)
			r.Post("/plan", h.PlanHACluster)
			r.Post("/setup", h.SetupHACluster)
			r.Get("/status", h.GetHAClusterStatus)
			r.Post("/auth", h.AuthHAClusterHosts)
			r.Post("/hosts-fix", h.ApplyHAHostsFix)
			r.Post("/hosts-fix/revert", h.RevertHAHostsFix)
			r.Post("/nodes", h.AddHAClusterNode)
			r.Delete("/nodes/{name}", h.RemoveHAClusterNode)
		})
	})
}
