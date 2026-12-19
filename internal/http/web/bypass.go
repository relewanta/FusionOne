package web

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/service"
)

func (h *Handler) HandleBypass(w http.ResponseWriter, r *http.Request) {
	if h.r1Quotes != nil {
		h.HandleR1Bypass(w, r)
		return
	}
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Unauthorized")
		return
	}
	if h.services.Bypass == nil {
		httputil.RespondError(w, 503, "Обход пока недоступен")
		return
	}
	view, err := h.services.Bypass.View(r.Context(), id)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить расход обходного трафика")
		return
	}
	httputil.RespondJSON(w, 200, view)
}
func (h *Handler) HandleBypassPay(w http.ResponseWriter, r *http.Request) {
	if h.rejectLegacyPurchase(w) {
		return
	}
	id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Unauthorized")
		return
	}
	if h.services.Bypass == nil {
		httputil.RespondError(w, 503, "Обход пока недоступен")
		return
	}
	if h.state != nil && !h.state.IncrementRateLimit("bypass_pay:"+id.String(), 5, time.Minute) {
		httputil.RespondError(w, 429, "Слишком много попыток оплаты")
		return
	}
	var req struct {
		PackageID string `json:"package_id"`
	}
	if err = httputil.DecodeJSON(r, w, &req, 4096); err != nil {
		httputil.RespondError(w, 400, "Неверный формат запроса")
		return
	}
	packageID, err := uuid.Parse(req.PackageID)
	if err != nil {
		httputil.RespondError(w, 400, "Неверный пакет")
		return
	}
	result, err := h.services.Bypass.CreateInvoice(r.Context(), h.payManager, id, packageID)
	if err != nil {
		if errors.Is(err, service.ErrActiveSubRequired) {
			httputil.RespondError(w, 400, "Сначала оплатите основной тариф")
			return
		}
		if errors.Is(err, service.ErrBypassUnavailable) {
			httputil.RespondError(w, 400, err.Error())
			return
		}
		httputil.RespondError(w, 503, "Не удалось создать счёт. Попробуйте позже.")
		return
	}
	httputil.RespondJSON(w, 200, result)
}
func (h *Handler) HandleCombinedSubscription(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if h.services.Subscription == nil {
		http.Error(w, "Subscription unavailable", 503)
		return
	}
	response, err := h.services.Subscription.Response(r.Context(), r.PathValue("token"), r.Header)
	if err != nil {
		if errors.Is(err, service.ErrSubscriptionNotFound) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Subscription temporarily unavailable", 503)
		return
	}
	for key, values := range response.Headers {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	// Never send the panel's primary-account page for a combined subscription.
	w.Header().Del("Profile-Web-Page-Url")
	if page := h.subscriptionManagementURL(response.HasTelegram); page != "" {
		w.Header().Set("Profile-Web-Page-Url", page)
	}
	w.Header().Set("Content-Type", response.ContentType)
	if w.Header().Get("Profile-Title") == "" {
		w.Header().Set("Profile-Title", "base64:"+base64.StdEncoding.EncodeToString([]byte("VPN — прямые и обходные подключения")))
	}
	if w.Header().Get("Profile-Update-Interval") == "" {
		w.Header().Set("Profile-Update-Interval", "1")
	}
	// A single header cannot describe unlimited direct + metered bypass traffic.
	// Show the real bypass balance in the account, not a misleading common quota.
	w.Header().Set("Subscription-Userinfo", "expire="+strconv.FormatInt(response.ExpiresAt.Unix(), 10))
	_, _ = w.Write(response.Body)
}

func (h *Handler) subscriptionManagementURL(hasTelegram bool) string {
	if hasTelegram {
		if bot := h.getBotUsername(); bot != "" {
			// Main Mini App is configured in BotFather. No account token goes
			// into this URL: the Mini App authenticates signed Telegram initData.
			link := url.URL{Scheme: "https", Host: "t.me", Path: "/" + bot, RawQuery: "startapp"}
			return link.String()
		}
	}
	if h.cfg == nil {
		return ""
	}
	base, err := url.Parse(h.cfg.UserDomain)
	if err != nil || base.Scheme != "https" || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return ""
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/dashboard"
	base.RawPath = ""
	return base.String()
}
