package http

import (
	"net/http"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/admin"
	appMiddleware "remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
)

func registerAdminRoutes(routes routeRegistrar, h *admin.Handler, cfg *config.Config, users repository.AdminUserRepository) {
	teamOnly := func(next http.HandlerFunc) http.HandlerFunc {
		return appMiddleware.AdminAuthWithService(cfg.JWTAdminSecret, next, users, cfg)
	}
	ownerOnly := func(next http.HandlerFunc) http.HandlerFunc {
		return appMiddleware.RequireAdminWithService(cfg.JWTAdminSecret, next, users, cfg)
	}
	routes.HandleFunc("POST /api/admin/login", h.HandleWebAdminLogin)
	routes.HandleFunc("POST /api/admin/logout", h.HandleWebAdminLogout)
	// Root-issued recovery capability is limited to MFA enrollment and returns no session.
	routes.HandleFunc("POST /api/admin/mfa/recovery/start", h.HandleOwnerMFARecoveryStart)
	routes.HandleFunc("POST /api/admin/mfa/recovery/complete", h.HandleOwnerMFARecoveryComplete)
	routes.HandleFunc("GET /api/admin/operations", ownerOnly(h.HandleOperations))
	routes.HandleFunc("POST /api/admin/operations", ownerOnly(h.Audited(h.HandleOperations)))
	routes.HandleFunc("GET /api/admin/security", teamOnly(h.HandleSecurity))
	routes.HandleFunc("POST /api/admin/security", teamOnly(h.Audited(h.HandleSecurity)))
	routes.HandleFunc("GET /api/admin/me", teamOnly(h.HandleWebAdminMe))
	routes.HandleFunc("GET /api/admin/users", teamOnly(h.HandleWebAdminUsers))
	routes.HandleFunc("GET /api/admin/user_history", teamOnly(h.HandleWebAdminUserHistory))
	routes.HandleFunc("GET /api/admin/settings", teamOnly(h.HandleWebAdminSettingsGet))
	routes.HandleFunc("POST /api/admin/support/read", teamOnly(h.HandleWebAdminSupportRead))
	routes.HandleFunc("GET /api/admin/support/tickets", teamOnly(h.HandleWebAdminSupportTickets))
	routes.HandleFunc("GET /api/admin/support/messages", teamOnly(h.HandleWebAdminSupportMessages))
	routes.HandleFunc("POST /api/admin/support/reply", teamOnly(h.Audited(h.HandleWebAdminSupportReply)))
	routes.HandleFunc("GET /api/admin/support/notes", teamOnly(h.HandleSupportNotes))
	routes.HandleFunc("POST /api/admin/support/notes", teamOnly(h.Audited(h.HandleSupportNotes)))
	routes.HandleFunc("POST /api/admin/support/claim", teamOnly(h.Audited(h.HandleSupportClaim)))
	routes.HandleFunc("POST /api/admin/support/close", teamOnly(h.Audited(h.HandleWebAdminSupportClose)))
	routes.HandleFunc("GET /api/admin/support/templates", teamOnly(h.HandleWebAdminSupportTemplates))
	routes.HandleFunc("POST /api/admin/support/templates", ownerOnly(h.Audited(h.HandleWebAdminSupportTemplates)))
	routes.HandleFunc("DELETE /api/admin/support/templates", ownerOnly(h.Audited(h.HandleWebAdminSupportTemplates)))
	routes.HandleFunc("GET /api/admin/mailings", ownerOnly(h.HandleAdminMailings))
	routes.HandleFunc("GET /api/admin/audit", ownerOnly(h.HandleAdminAudit))
	routes.HandleFunc("GET /api/admin/logs", ownerOnly(h.HandleFullLogs))
	routes.HandleFunc("POST /api/admin/logs/erase", ownerOnly(h.Audited(h.HandleEraseLogs)))
	routes.HandleFunc("GET /api/admin/stats", ownerOnly(h.HandleWebAdminStats))
	routes.HandleFunc("GET /api/admin/notifications", ownerOnly(h.HandleNotifications))
	routes.HandleFunc("PUT /api/admin/notifications/scenarios", ownerOnly(h.Audited(h.HandleNotificationScenarios)))
	routes.HandleFunc("POST /api/admin/add_days", ownerOnly(h.Audited(h.HandleWebAdminAddDays)))
	routes.HandleFunc("POST /api/admin/set_devices", ownerOnly(h.Audited(h.HandleWebAdminSetDevices)))
	routes.HandleFunc("GET /api/admin/promocodes", ownerOnly(h.HandleWebAdminPromos))
	routes.HandleFunc("POST /api/admin/promocodes", ownerOnly(h.Audited(h.HandleWebAdminPromos)))
	routes.HandleFunc("PUT /api/admin/promocodes", ownerOnly(h.Audited(h.HandleWebAdminPromos)))
	routes.HandleFunc("DELETE /api/admin/promocodes", ownerOnly(h.Audited(h.HandleWebAdminPromos)))
	routes.HandleFunc("POST /api/admin/settings_save", ownerOnly(h.Audited(h.HandleWebAdminSettingsSave)))
	routes.HandleFunc("POST /api/admin/guide-images", ownerOnly(h.Audited(h.HandleGuideImageUpload)))
	routes.HandleFunc("GET /api/admin/guide-images", ownerOnly(h.HandleGuideImagesList))
	routes.HandleFunc("DELETE /api/admin/guide-images/{id}", ownerOnly(h.Audited(h.HandleGuideImageDelete)))
	routes.HandleFunc("GET /api/admin/guide-images/{id}", ownerOnly(h.HandleGuideImagePreview))
	routes.HandleFunc("POST /api/admin/logo", ownerOnly(h.Audited(h.HandleWebAdminSetLogo)))
	routes.HandleFunc("POST /api/admin/mailing", ownerOnly(h.Audited(h.HandleWebAdminMailing)))
	routes.HandleFunc("GET /api/admin/team", ownerOnly(h.HandleWebAdminTeam))
	routes.HandleFunc("POST /api/admin/team", ownerOnly(h.Audited(h.HandleWebAdminTeam)))
	routes.HandleFunc("DELETE /api/admin/team", ownerOnly(h.Audited(h.HandleWebAdminTeam)))
	routes.HandleFunc("GET /api/admin/bypass", ownerOnly(h.HandleBypassConfig))
	routes.HandleFunc("POST /api/admin/bypass", ownerOnly(h.Audited(h.HandleBypassConfig)))
	routes.HandleFunc("PUT /api/admin/bypass/packages/{id}", ownerOnly(h.Audited(h.HandleBypassPackage)))
	routes.HandleFunc("GET /api/admin/tariffs", ownerOnly(h.HandleWebAdminTariffs))
	routes.HandleFunc("POST /api/admin/tariffs", ownerOnly(h.Audited(h.HandleWebAdminTariffs)))
	routes.HandleFunc("PUT /api/admin/tariffs/{id}", ownerOnly(h.Audited(h.HandleWebAdminTariffItem)))
	routes.HandleFunc("DELETE /api/admin/tariffs/{id}", ownerOnly(h.Audited(h.HandleWebAdminTariffItem)))
	routes.HandleFunc("GET /api/admin/squads", ownerOnly(h.HandleWebAdminSquads))
	routes.HandleFunc("GET /api/admin/automations", ownerOnly(h.HandleWebAdminAutomations))
	routes.HandleFunc("POST /api/admin/automations", ownerOnly(h.Audited(h.HandleWebAdminAutomations)))
	routes.HandleFunc("PUT /api/admin/automations/{id}", ownerOnly(h.Audited(h.HandleWebAdminAutomationItem)))
	routes.HandleFunc("DELETE /api/admin/automations/{id}", ownerOnly(h.Audited(h.HandleWebAdminAutomationItem)))
}
