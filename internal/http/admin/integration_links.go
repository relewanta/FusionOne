package admin

import (
	"net/url"
	"strings"

	"remnawave-fusion/internal/repository"
)

// Read-only public addresses. Credentials and webhook secrets never belong here.
type integrationLinks struct {
	PlategaCallbackURL string `json:"platega_callback_url"`
	MiniAppURL         string `json:"mini_app_url"`
}

func publicIntegrationURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "\r\n\t") {
		return ""
	}
	return u.String()
}

func (h *Handler) settingsResponse(settings repository.AppSettings) adminSettingsRecord {
	record := settingsRecord(settings)
	links := &integrationLinks{}
	if h.cfg != nil {
		// Payment callbacks are served on the account domain. WEBHOOK_DOMAIN
		// controls Telegram webhook registration and may point elsewhere.
		if base := publicIntegrationURL(h.cfg.UserDomain); base != "" {
			links.PlategaCallbackURL = strings.TrimRight(base, "/") + "/payment/webhook"
			links.MiniAppURL = strings.TrimRight(base, "/") + "/app/"
		}
		if h.cfg.MiniAppURL != "" {
			links.MiniAppURL = publicIntegrationURL(h.cfg.MiniAppURL)
		}
	}
	record.IntegrationLinks = links
	return record
}
