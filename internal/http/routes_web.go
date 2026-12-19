package http

import (
	"net/http"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/i18n"
	appMiddleware "remnawave-fusion/internal/middleware"
)

func registerWebRoutes(routes routeRegistrar, h *web.Handler, cfg *config.Config) {
	userOnly := func(next http.HandlerFunc) http.HandlerFunc {
		return appMiddleware.UserAuth(cfg.JWTUserSecret, h.RequireAgreements(next))
	}
	signedIn := func(next http.HandlerFunc) http.HandlerFunc { return appMiddleware.UserAuth(cfg.JWTUserSecret, next) }
	routes.HandleFunc("GET /logo.png", h.HandleLogo)
	routes.HandleFunc("GET /api/web/config", h.HandleWebConfig)
	routes.HandleFunc("GET /api/web/guide-images/{id}", h.HandleGuideImage)
	routes.HandleFunc("GET /api/web/guides", h.HandleGuideArticles)
	routes.HandleFunc("GET /api/web/guides/{slug}", h.HandleGuideArticles)
	routes.HandleFunc("GET /api/redirect-script.js", h.HandleAppRedirectScript)
	routes.HandleFunc("GET /api/redirect", h.HandleAppRedirect)
	routes.HandleFunc("GET /api/files/{id}", h.HandleGetFile)
	routes.HandleFunc("GET /api/sub/{token}", h.HandleCombinedSubscription)
	routes.HandleFunc("POST /api/auth/send-code", h.HandleSendOTP)
	routes.HandleFunc("POST /api/auth/verify", h.HandleVerifyOTP)
	routes.HandleFunc("POST /api/auth/telegram/miniapp", h.HandleTelegramMiniAppAuth)
	routes.HandleFunc("POST /api/auth/logout", h.HandleLogout)
	routes.HandleFunc("POST /api/user/payments/abandon", userOnly(h.HandleAbandonPayment))
	routes.HandleFunc("GET /api/user/order-options", userOnly(h.HandleR1PurchaseOptions))
	routes.HandleFunc("POST /api/user/orders/{id}/pay", userOnly(h.HandleR1OrderPay))
	routes.HandleFunc("POST /api/user/orders/quote", userOnly(h.HandleR1Quote))
	routes.HandleFunc("GET /api/user/orders", userOnly(h.HandleR1Orders))
	routes.HandleFunc("GET /api/user/orders/{id}", userOnly(h.HandleR1Order))
	routes.HandleFunc("GET /api/user/conditions", userOnly(h.HandleR1Conditions))
	routes.HandleFunc("GET /api/user/payments", userOnly(h.HandlePaymentHistory))
	routes.HandleFunc("POST /api/user/subscription/rotate", userOnly(h.HandleRotateSubscription))
	routes.HandleFunc("GET /api/user/payments/{id}", userOnly(h.HandlePaymentStatus))
	routes.HandleFunc("GET /api/user/me", signedIn(h.HandleGetMe))
	routes.HandleFunc("GET /api/user/notifications", userOnly(h.HandleNotificationPreferences))
	routes.HandleFunc("PUT /api/user/notifications", userOnly(h.HandleNotificationPreferences))
	routes.HandleFunc("POST /api/user/notifications/timezone", userOnly(h.HandleNotificationTimezone))
	routes.HandleFunc("POST /api/user/notifications/open", userOnly(h.HandleNotificationClick))
	routes.HandleFunc("GET /api/user/bypass", userOnly(h.HandleBypass))
	routes.HandleFunc("POST /api/user/bypass/pay", userOnly(h.HandleBypassPay))
	routes.HandleFunc("POST /api/user/agreements/accept", signedIn(h.HandleAcceptAgreements))
	routes.HandleFunc("POST /api/user/onboarding/complete", userOnly(h.HandleCompleteOnboarding))
	routes.HandleFunc("GET /api/user/link/telegram", signedIn(h.HandleGenerateTelegramLink))
	routes.HandleFunc("POST /api/user/pay", userOnly(h.HandlePay))
	routes.HandleFunc("POST /api/user/email/send-code", signedIn(h.HandleLinkEmailSend))
	routes.HandleFunc("POST /api/user/email/verify", signedIn(h.HandleLinkEmailVerify))
	routes.HandleFunc("POST /api/user/devices/buy", userOnly(h.HandleBuyDevice))
	routes.HandleFunc("POST /api/user/promo", userOnly(h.HandlePromo))
	routes.HandleFunc("POST /api/user/devices/{id}/unbind", userOnly(h.HandleR1DeviceUnbind))
	routes.HandleFunc("GET /api/user/devices", userOnly(h.HandleGetDevices))
	routes.HandleFunc("GET /api/user/devices/cancel", userOnly(h.HandleDeviceDecreaseView))
	routes.HandleFunc("POST /api/user/devices/cancel", userOnly(h.HandleCancelDeviceSlot))
	routes.HandleFunc("DELETE /api/user/devices/{hwid}", userOnly(h.HandleDeleteDevice))
	routes.HandleFunc("GET /api/user/support/messages", signedIn(h.HandleGetSupportMessages))
	routes.HandleFunc("POST /api/user/support/messages", signedIn(h.HandleSendSupportMessage))
	routes.HandleFunc("GET /api/user/support/state", signedIn(h.HandleSupportState))
	routes.HandleFunc("POST /api/user/support/read", signedIn(h.HandleSupportRead))
	routes.HandleFunc("GET /api/lang", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(i18n.GetRawJSON())
	})
}
