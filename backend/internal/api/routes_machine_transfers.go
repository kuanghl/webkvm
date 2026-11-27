package api

import (
	"github.com/go-chi/chi/v5"
)

// registerMachineTransferRoutes owns the /api/machine-transfers routes.
func registerMachineTransferRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/machine-transfers", func(r chi.Router) {
		r.Use(h.requireCapability("console"))
		r.Get("/", h.MachineTransfersAll)
		r.Post("/clear", h.MachineTransfersClearFinished)
		r.Post("/{job}/cancel", h.MachineTransferCancelJob)
		r.Post("/{job}/pause", h.MachineTransferPauseJob)
		r.Post("/{job}/resume", h.MachineTransferResumeJob)
		r.Delete("/{job}", h.MachineTransferRemoveJob)
	})
}
