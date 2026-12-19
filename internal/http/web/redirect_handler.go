package web

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"

	"remnawave-fusion/internal/applinks"
	"remnawave-fusion/internal/repository"
)

func (h *Handler) HandleAppRedirect(w http.ResponseWriter, r *http.Request) {
	app := r.URL.Query().Get("app")
	targetUrl := strings.TrimSpace(r.URL.Query().Get("url"))

	openOnly := r.URL.Query().Get("open") == "1"
	if app == "" || (!openOnly && targetUrl == "") {
		http.Error(w, "Bad Request: missing parameters", http.StatusBadRequest)
		return
	}

	parsedURL, err := url.Parse(targetUrl)
	if !openOnly && (err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "") {
		http.Error(w, "Bad Request: invalid target URL scheme or format", http.StatusBadRequest)
		return
	}

	st, err := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
	if err != nil {
		http.Error(w, "Настройки подключения временно недоступны", http.StatusServiceUnavailable)
		return
	}
	var scheme string
	var encrypted bool
	for _, a := range st.VpnApps {
		if a.ID == app {
			scheme, encrypted = a.Scheme, a.EncryptedLinks
			break
		}
	}
	scheme = applinks.Scheme(app, scheme)

	appURL, err := url.Parse(scheme)
	if err != nil || appURL.Scheme == "" || !strings.HasPrefix(strings.ToLower(scheme), strings.ToLower(appURL.Scheme)+"://") {
		http.Error(w, "Bad Request: invalid app scheme", http.StatusBadRequest)
		return
	}
	switch strings.ToLower(appURL.Scheme) {
	case "http", "https", "javascript", "vbscript", "data", "file", "ftp", "blob", "about":
		http.Error(w, "Bad Request: invalid app scheme", http.StatusBadRequest)
		return
	}

	var finalURL string
	if openOnly {
		finalURL = appURL.Scheme + "://"
	} else {
		link, err := applinks.Build(app, scheme, targetUrl, encrypted, st.AppName)
		if err != nil {
			http.Error(w, "Не удалось подготовить ссылку подключения", http.StatusBadRequest)
			return
		}
		finalURL = link.ImportURL
	}
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("Referrer-Policy", "no-referrer")

	html := fmt.Sprintf(`<!DOCTYPE html>
<html lang="ru">
<head>
    <meta charset="utf-8">
    <title>Подключение к VPN...</title>
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <style>
        body { 
            font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif; 
            text-align: center; 
            margin: 0;
            padding: 40px 20px;
            background: #09090b; 
            color: #ffffff; 
            display: flex;
            align-items: center;
            justify-content: center;
            min-height: 80vh;
            box-sizing: border-box;
        }
        .card { 
            background: #121212; 
            padding: 32px 24px; 
            border-radius: 28px; 
            border: 1px solid rgba(255,255,255,0.08); 
            max-width: 360px; 
            width: 100%%;
            box-shadow: 0 10px 40px rgba(0,0,0,0.5); 
        }
        h2 { font-size: 20px; font-weight: 700; margin: 0 0 10px 0; }
        p { font-size: 13px; color: #a1a1aa; line-height: 1.5; margin: 0 0 24px 0; }
        .btn { 
            display: inline-flex; 
            align-items: center;
            justify-content: center;
            padding: 16px 24px; 
            background: #3b82f6; 
            color: #ffffff; 
            text-decoration: none; 
            border-radius: 18px; 
            font-weight: 700; 
            font-size: 15px;
            width: 100%%; 
            box-sizing: border-box; 
            box-shadow: 0 4px 14px rgba(59,130,246,0.4);
        }
    </style>
</head>
<body>
    <div class="card">
        <h2>Открываем VPN...</h2>
        <p>Сейчас вы будете перенаправлены в приложение. Если оно не открылось автоматически, нажмите на кнопку ниже:</p>
        <a id="vpn-import" class="btn" href="%s">Открыть приложение</a>
    </div>
    <script src="/api/redirect-script.js" defer></script>
</body>
</html>`, html.EscapeString(finalURL))

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(html))
}
