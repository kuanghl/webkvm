package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerUserRoutes owns the /api/users routes.
func registerUserRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/users", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(modelsRoleAdmin()))
			r.Get("/", h.ListUsers)
			r.Post("/", h.CreateUser)
			r.Post("/import", h.ImportUser)
			r.Post("/sync", h.SyncUsers)
			r.Post("/sync/now", h.SyncUsersNow)
			r.Post("/sync/promote", h.PromoteUsers)
			r.Put("/{username}", h.UpdateUser)
			r.Delete("/{username}", h.DeleteUser)
			r.Post("/{username}/revoke-sessions", h.RevokeUserSessions)
			r.Get("/{username}/usage", h.GetUserQuotaUsage)
		})
		// Self-service: any authenticated user can change their own
		// password (and only their own — handler enforces username).
		r.Put("/me/password", h.ChangeMyPassword)
		// Self-service: a user may see their own quota consumption.
		// Registered before the admin-only /{username}/usage above would
		// match, since chi resolves the static "me" segment first.
		r.Get("/me/usage", h.GetMyQuotaUsage)
	})
}
