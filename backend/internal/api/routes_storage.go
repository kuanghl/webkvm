package api

import (
	"github.com/go-chi/chi/v5"
	"net/http"
	"webkvm/internal/auth"
)

// registerStorageRoutes owns the /api/storage routes.
func registerStorageRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/storage", func(r chi.Router) {
		r.Get("/pools", h.withNodeSelector(func(x *Handler) http.HandlerFunc { return x.ListPools }))
		r.Get("/pools/breakdown", h.GetStorageBreakdown)
		r.Get("/volumes", h.withNodeSelector(func(x *Handler) http.HandlerFunc { return x.ListVolumes }))
		r.Get("/isos", h.withNodeSelector(func(x *Handler) http.HandlerFunc { return x.ListISOs }))
		r.Get("/jobs/{id}", h.GetDownloadJob)

		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/volumes", h.CreateVolume)
			r.Patch("/volumes/{pool}/{name}", h.ResizeVolume)
			r.Post("/upload-iso", h.UploadISO)
			r.Post("/upload-iso/raw", h.UploadISOByCURL)
			r.Post("/upload-disk", h.UploadDisk)
			r.Post("/download-iso", h.DownloadISO)
			r.Post("/jobs/{id}/pause", h.PauseDownloadJob)
			r.Post("/jobs/{id}/resume", h.ResumeDownloadJob)
			r.Post("/jobs/{id}/cancel", h.CancelDownloadJob)
			r.Post("/probe-disk", h.ProbeStorageDisk)
			// Moving a volume or ISO between pools stays at operator
			// level: it is bounded by the caller's pool ACL and never
			// defines or reconfigures a pool.
			r.Post("/volumes/{pool}/{name}/move", h.MoveVolume)
		})

		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			// Creating/updating a storage pool is a host-level
			// mutation (pool paths map to host directories; CIFS creds in
			// UpdatePool), so it must be admin-only — operators keep full
			// read access (GET /pools) and volume/ISO uploads, but cannot
			// define or reconfigure pools.
			r.Post("/pools", h.CreatePool)
			r.Put("/pools/{name}", h.UpdatePool)
			r.Delete("/pools/{name}", h.DeletePool)
			r.Post("/browse-remote", h.BrowseRemote)
			// Local folder picker for the pool path. Admin-only for the
			// same reason as pool creation itself: it reads directory
			// names off the server's own filesystem.
			r.Post("/browse-local", h.BrowseLocal)
			r.Delete("/volumes/{pool}/{name}", h.DeleteVolume)
			r.Put("/volumes/{pool}/{name}/owner", h.SetVolumeOwner)
			r.Delete("/isos/{pool}/{name}", h.DeleteISO)
			r.Patch("/isos/{pool}/{name}", h.RenameISO)
		})
	})
}
