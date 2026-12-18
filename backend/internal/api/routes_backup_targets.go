package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
	"webkvm/internal/models"
)

// registerBackupTargetRoutes owns the /api/backup/targets routes.
func registerBackupTargetRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/backup/targets", func(r chi.Router) {
		r.Use(auth.RequireRole(modelsRoleAdmin()))
		r.Get("/", h.ListBackupTargets)
		r.Group(func(r chi.Router) {
			r.Post("/", h.CreateBackupTarget)
			r.Post("/test", h.TestBackupTarget)
			r.Put("/{id}", h.UpdateBackupTarget)
			r.Delete("/{id}", h.DeleteBackupTarget)
			r.Post("/{id}/run", h.BackupNow)
			r.Get("/{id}/files", h.ListBackupsOnTarget)
			r.Delete("/{id}/files/{filename}", h.DeleteBackupFile)
			r.Delete("/{id}/config", h.DeleteBackupConfig)
			r.Delete("/{id}/runs/{suffix}", h.DeleteBackupRun)
			r.Post("/{id}/restore", h.RestoreBackup)
			r.Post("/{id}/restore-as-vm", h.RestoreAsVM)
			r.Get("/{id}/verify", h.VerifyBackup)
			r.Post("/{id}/verify-restore", h.VerifyRestoreBackup)
			r.Post("/{id}/reconcile", h.ReconcileBackupTarget)
			r.Post("/{id}/prune", h.PruneBackupTarget)
			r.Get("/{id}/chains", h.ListBackupChains)
			r.Delete("/{id}/chains/{vmid}", h.DeleteBackupChain)
		})
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(models.RoleAdmin))
			r.Get("/checkpoints/{vmid}", h.ListCheckpoints)
		})
	})
}
