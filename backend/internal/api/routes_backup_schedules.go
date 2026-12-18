package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerBackupScheduleRoutes owns the /api/backup/schedules routes.
func registerBackupScheduleRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/backup/schedules", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/", h.ListBackupSchedules)
		r.Group(func(r chi.Router) {
			r.Post("/", h.CreateBackupSchedule)
			r.Put("/{id}", h.UpdateBackupSchedule)
			r.Delete("/{id}", h.DeleteBackupSchedule)
			r.Post("/{id}/run", h.RunBackupSchedule)
		})
	})
}
