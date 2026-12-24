package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"remnawave-fusion/internal/auth"
	"strconv"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/hibiken/asynq"
	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/storage"
)

type Handler struct {
	r1Revocations  *service.SessionRevocations
	r1Links        *service.AccountLinkService
	r1Sessions     service.RestoreOTPSource
	r1OTP          RestoreOTPPort
	r1Quotes       *v1candidate.PurchaseQuotes
	r1PaymentCheck func(context.Context, string, string) error
	r1Sales        *v1candidate.SalesStore
	r1Devices      *v1candidate.DeviceAdmissionStore
	r1Orders       *v1candidate.OrderReads
	r1Periods      *v1candidate.PeriodAllocator
	authNow        func() time.Time
	paymentQueue   *asynq.Client
	cfg            *config.Config
	repo           *repository.Repository
	services       *service.Services
	payManager     *payment.Manager
	remClient      *remapi.ClientExt
	state          *state.Manager
	teleBot        *tele.Bot
	storageManager *storage.Manager
}

func NewHandler(
	cfg *config.Config,
	repo *repository.Repository,
	services *service.Services,
	payManager *payment.Manager,
	remClient *remapi.ClientExt,
	sm *state.Manager,
	teleBot *tele.Bot,
	storageManager *storage.Manager,
	paymentQueue *asynq.Client,
) *Handler {
	return &Handler{
		paymentQueue:   paymentQueue,
		cfg:            cfg,
		repo:           repo,
		services:       services,
		payManager:     payManager,
		remClient:      remClient,
		state:          sm,
		teleBot:        teleBot,
		storageManager: storageManager,
	}
}

func (h *Handler) getBotUsername() string {
	if h.teleBot != nil && h.teleBot.Me != nil {
		return h.teleBot.Me.Username
	}
	if h.cfg != nil && telegramBotUsername.MatchString(h.cfg.BotUsername) {
		return h.cfg.BotUsername
	}
	return ""
}

var telegramBotUsername = regexp.MustCompile(`^[A-Za-z0-9_]{5,32}$`)

func (h *Handler) HandleWebConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	st, configErr := h.repo.LoadPublicSettings(r.Context(), h.cfg)
	if configErr != nil {
		httputil.RespondError(w, 503, "Настройки временно недоступны")
		return
	}

	botName := h.getBotUsername()
	supportUrl := ""
	if botName != "" {
		supportUrl = "https://t.me/" + botName
	}

	tariffs, err := h.repo.Tariff.ListActive(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить тарифы")
		return
	}
	if tariffs == nil {
		tariffs = []repository.Tariff{}
	}

	// Адреса лендинга и кабинета нужны фронтенду только если они на разных
	// доменах (задан LANDING_DOMAIN). Иначе пустые строки: ссылки остаются относительными.
	landingURL, userURL := "", ""
	if h.cfg.LandingDomain != "" {
		landingURL = h.cfg.LandingDomain
		userURL = h.cfg.UserDomain
	}

	trialReady := false
	if st.TrialEnabled {
		_, err := h.repo.TrialSquads(r.Context(), st.TrialTariffID)
		var configuration *repository.TrialConfigurationError
		if err != nil && !errors.As(err, &configuration) {
			httputil.RespondError(w, 503, "Не удалось проверить настройки пробного доступа")
			return
		}
		if err == nil {
			err = h.repo.ValidateTrialBypass(r.Context(), int64(st.TrialBypassGB)*1000000000)
			if err != nil && !errors.As(err, &configuration) {
				httputil.RespondError(w, 503, "Не удалось проверить настройки пробного трафика")
				return
			}
		}
		trialReady = err == nil
	}
	responseData := map[string]interface{}{
		"landing_url":         landingURL,
		"user_url":            userURL,
		"app_name":            st.AppName,
		"legal_version":       st.LegalVersion(),
		"documents_ready":     st.DocumentsReady(),
		"trial_enabled":       st.TrialEnabled,
		"trial_ready":         trialReady,
		"trial_days":          st.TrialDays,
		"trial_devices":       st.TrialDevices,
		"trial_bypass_gb":     st.TrialBypassGB,
		"app_logo_url":        "/logo.png",
		"privacy_url":         st.PrivacyUrl,
		"terms_url":           st.TermsUrl,
		"rules_url":           st.RulesUrl,
		"landing_faq_text":    st.LandingFAQText,
		"account_faq_text":    st.AccountFAQText,
		"account_faq_enabled": st.AccountFAQEnabled,
		"support_url":         supportUrl,
		"support_channel":     st.SupportChannel,
		"vpn_apps":            st.VpnApps,
		"tariffs":             tariffs,
		"r1_checkout":         h.r1Quotes != nil,
	}
	purchaseAvailable, err := h.PurchaseAvailable(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось проверить доступность покупки")
		return
	}
	responseData["purchase_available"] = purchaseAvailable

	// Read-only configured availability, never a Panel/API probe on a public read.
	// Unknown/disabled configuration must not advertise a package or squad IDs.
	responseData["bypass_enabled"] = false
	responseData["bypass_packages"] = []repository.BypassPackage{}
	if h.repo.Bypass != nil {
		configuration, e := h.repo.Bypass.Config(r.Context())
		if e == nil && configuration.Enabled && len(configuration.SquadIDs) > 0 {
			packages, e := h.repo.Bypass.Packages(r.Context(), true)
			if e == nil {
				valid := []repository.BypassPackage{}
				for _, p := range packages {
					if p.IsActive && p.Validate() == nil {
						valid = append(valid, p)
					}
				}
				responseData["bypass_enabled"] = len(valid) > 0
				responseData["bypass_packages"] = valid
			}
		}
	}
	publicBytes, _ := json.Marshal(responseData)
	sum := sha256.Sum256(publicBytes)
	revision := hex.EncodeToString(sum[:])
	responseData["public_revision"] = revision
	w.Header().Set("ETag", `"`+revision+`"`)

	httputil.RespondJSON(w, http.StatusOK, responseData)
}

func (h *Handler) HandleLogo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	if h.repo == nil || h.repo.Settings == nil {
		serveFallbackLogo(w, r)
		return
	}
	b64, err := h.repo.Settings.Get(r.Context(), "app_logo")
	if err == nil && b64 != "" {
		data, err := base64.StdEncoding.DecodeString(b64)
		if err == nil && len(data) <= 5*1024*1024 {
			mime := http.DetectContentType(data)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Type", mime)
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			_, _ = w.Write(data)
			return
		}
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	serveFallbackLogo(w, r)
}

func (h *Handler) HandleGetFile(w http.ResponseWriter, r *http.Request) {
	if h.r1Sessions != nil && h.serveRestoreFile(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("Referrer-Policy", "no-referrer")
	mode := r.URL.Query().Get("download")
	authorized := false
	if ticket := r.URL.Query().Get("ticket"); ticket != "" {
		if mode != "1" || h.validateFileTicket(r, r.PathValue("id"), ticket) != nil {
			httputil.RespondError(w, 403, "Ссылка истекла. Нажмите «Скачать» ещё раз в переписке.")
			return
		}
		authorized = true
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Del("Access-Control-Allow-Credentials")
	}
	if cookie, e := r.Cookie("admin_token"); !authorized && e == nil {
		if claims, e := auth.ValidateJWT(cookie.Value, h.cfg.JWTAdminSecret); e == nil {
			if admin, e := h.repo.AdminUser.GetByID(r.Context(), claims.ID); e == nil && admin != nil && (admin.Role == "admin" || admin.Role == "moderator") {
				issued := claims.SessionIssuedAt()
				revoked, e := h.repo.SessionRevoked(r.Context(), cookie.Value, "admin", strconv.Itoa(claims.ID), issued)
				authorized = e == nil && !revoked
			}
		}
	}
	if !authorized {
		cookie, e := r.Cookie("user_token")
		if e != nil {
			http.Error(w, "Unauthorized", 401)
			return
		}
		claims, e := auth.ValidateUserJWT(cookie.Value, h.cfg.JWTUserSecret)
		if e != nil {
			http.Error(w, "Unauthorized", 401)
			return
		}
		issued := claims.SessionIssuedAt()
		revoked, sessionErr := h.repo.SessionRevoked(r.Context(), cookie.Value, "user", claims.UserID.String(), issued)
		if sessionErr != nil || revoked {
			http.Error(w, "Session unavailable", 401)
			return
		}
		userID, e := h.resolveUserID(r.Context(), claims)
		if e != nil {
			http.Error(w, "Unauthorized", 401)
			return
		}
		authorized, e = h.repo.UserOwnsSupportFile(r.Context(), userID, r.PathValue("id"))
		if e != nil {
			http.Error(w, "File unavailable", 503)
			return
		}
	}
	if !authorized {
		http.NotFound(w, r)
		return
	}

	fileID := r.PathValue("id")
	if fileID == "" {
		http.Error(w, "Missing ID", http.StatusBadRequest)
		return
	}

	file, err := h.repo.File.GetByID(r.Context(), fileID)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}

	if mode == "link" {
		ticket, err := h.issueFileTicket(r, fileID)
		if err != nil {
			httputil.RespondError(w, 503, "Не удалось подготовить скачивание")
			return
		}
		link := &url.URL{Path: "/api/files/" + fileID, RawQuery: url.Values{"download": {"1"}, "ticket": {ticket}}.Encode()}
		httputil.RespondJSON(w, 200, map[string]string{"url": link.String(), "file_name": file.OriginalFilename})
		return
	}
	isSafeInline := file.MimeType == "image/jpeg" || file.MimeType == "image/png" || file.MimeType == "image/webp" || file.MimeType == "video/mp4"

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": file.OriginalFilename})
	if isSafeInline && mode != "1" {
		disposition = mime.FormatMediaType("inline", map[string]string{"filename": file.OriginalFilename})
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")
	w.Header().Set("Content-Type", file.MimeType)
	w.Header().Set("Content-Disposition", disposition)

	if h.r1Sessions != nil {
		content, err := h.storageManager.OpenFile(r.Context(), file.StorageBackend, file.StorageKey)
		if err != nil {
			httputil.RespondError(w, 503, "file_unavailable")
			return
		}
		defer content.Close()
		http.ServeContent(w, r, file.OriginalFilename, time.Time{}, content)
		return
	}
	if file.StorageBackend != "" && file.StorageBackend != "local" {
		http.NotFound(w, r)
		return
	}
	content, err := h.storageManager.OpenLocalFile(r.Context(), file.StorageKey)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer content.Close()
	info, err := content.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, file.OriginalFilename, info.ModTime(), content)
}
