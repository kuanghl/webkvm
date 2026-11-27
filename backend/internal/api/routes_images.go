package api

import (
	"github.com/go-chi/chi/v5"
	"net/http"
	"webkvm/internal/auth"
)

// registerImageRoutes owns the /api/images routes.
func registerImageRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/images", func(r chi.Router) {
		r.Get("/containers", h.ListContainerImages)
		r.Get("/cloud-base", h.ListBaseCloudImages)
		r.Get("/isos", h.withNodeSelector(func(x *Handler) http.HandlerFunc { return x.ListISOs }))
		// Where Incus caches container images. Readable by anyone who
		// can see the images; changing it is a daemon-wide setting and
		// stays admin-only below.
		r.Get("/incus-volume", h.GetIncusImagesVolume)

		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/containers/pull", h.PullContainerImage)
			r.Post("/cloud-base/pull", h.PullBaseCloudImage)
			r.Post("/isos/download", h.DownloadISO)
		})

		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			r.Delete("/containers/{fingerprint}", h.DeleteContainerImage)
			r.Delete("/cloud-base/{id}", h.DeleteBaseCloudImage)
			r.Delete("/isos/{pool}/{name}", h.DeleteISO)
			r.Put("/incus-volume", h.SetIncusImagesVolume)
		})
	})
}
