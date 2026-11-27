package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerMachineRoutes owns the /api/ssh-machines routes.
func registerMachineRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/ssh-machines", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(h.requireCapability("console"))
			r.Get("/", h.ListMachines)
			r.Get("/{id}", h.GetMachine)
		})
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("operator"))
			r.Post("/", h.CreateMachine)
			r.Put("/{id}", h.UpdateMachine)
			r.Delete("/{id}", h.DeleteMachine)
			r.Post("/{id}/test", h.MachineTest)
			r.Post("/{id}/hostkey", h.MachineAcceptHostKey)
		})
		r.Group(func(r chi.Router) {
			r.Use(h.requireCapability("console"))
			r.Post("/{id}/terminal-ticket", h.MachineTerminalTicket)
			r.Get("/{id}/terminal", h.MachineTerminal)
			r.Get("/{id}/sftp/list", h.MachineSFTPList)
			r.Get("/{id}/sftp/stat", h.MachineSFTPStat)
			r.Get("/{id}/sftp/sizes", h.MachineSFPTSizes)
			r.Get("/{id}/sftp/read", h.MachineSFTPRead)
			r.Post("/{id}/sftp/write", h.MachineSFTPWrite)
			r.Post("/{id}/sftp/mkdir", h.MachineSFTPMkdir)
			r.Post("/{id}/sftp/delete", h.MachineSFTPDelete)
			r.Post("/{id}/sftp/rename", h.MachineSFTRename)
			r.Post("/{id}/sftp/chmod", h.MachineSFTPChmod)
			r.Get("/{id}/sftp/realpath", h.MachineSFTPRealpath)
			r.Get("/{id}/metrics", h.MachineMetrics)
			r.Post("/{id}/transfers", h.MachineTransferStart)
			r.Get("/{id}/transfers", h.MachineTransferList)
			r.Post("/{id}/transfers/{job}/cancel", h.MachineTransferCancel)
			r.Get("/{id}/transfers/{job}/result", h.MachineTransferResult)
			r.Delete("/{id}/transfers/{job}", h.MachineTransferRemove)
		})
	})
}
