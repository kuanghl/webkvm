package api

import (
	"github.com/go-chi/chi/v5"
	"webkvm/internal/auth"
)

// registerAuthRoutes owns the /api/auth routes.
func registerAuthRoutes(r chi.Router, h *Handler, deps RouterDeps) {
	r.Route("/api/auth", func(r chi.Router) {
		r.Post("/login", h.Login)
		r.Get("/oidc/status", h.GetOIDCStatus)
		r.Get("/oidc/login", h.OIDCLogin)
		r.Get("/oidc/callback", h.OIDCCallback)
		r.Post("/login/2fa", h.Login2FA)
		r.Post("/webauthn/login/begin", h.WebAuthnLoginBegin)
		r.Post("/webauthn/login/finish", h.WebAuthnLoginFinish)
		// Logout/refresh/me/2fa/webauthn are authenticated; the auth middleware
		// already enforces the JWT.
		r.Post("/logout", h.Logout)
		r.Post("/refresh", h.Refresh)
		r.Get("/me", h.Me)
		r.Post("/2fa/setup", h.Setup2FA)
		r.Post("/2fa/enable", h.Enable2FA)
		r.Post("/2fa/disable", h.Disable2FA)

		r.Group(func(r chi.Router) {
			r.Use(auth.RequireAtLeast("viewer"))
			r.Post("/webauthn/register/begin", h.WebAuthnRegisterBegin)
			r.Post("/webauthn/register/finish", h.WebAuthnRegisterFinish)
			r.Get("/webauthn/credentials", h.WebAuthnListCredentials)
			r.Put("/webauthn/credentials/{id}", h.WebAuthnUpdateCredential)
			r.Delete("/webauthn/credentials/{id}", h.WebAuthnDeleteCredential)
		})
	})
}
