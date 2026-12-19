package admin

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"golang.org/x/crypto/bcrypt"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/logger"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
)

type Handler struct {
	r1Revocations *service.SessionRevocations
	r1Sessions    service.RestoreOTPSource
	r1AuthNow     func() time.Time
	r1Operations  OwnerOperationsReader
	r1Sources     *OwnerSourcesHTTP
	logs          *logger.ManagedLogs
	security      *service.AdminSecurityService
	cfg           *config.Config
	repo          *repository.Repository
	services      *service.Services
	asynqClient   *asynq.Client
	state         *state.Manager
	notifier      notifier.Notifier
}

// The current account comes from the database-backed authentication middleware,
// never from the browser's stored role.
func (h *Handler) HandleWebAdminMe(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Сеанс истёк. Войдите заново.")
		return
	}
	user, err := h.repo.AdminUser.GetByID(r.Context(), claims.ID)
	if err != nil {
		httputil.RespondError(w, http.StatusServiceUnavailable, "Не удалось проверить сеанс")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]any{"id": user.ID, "login": user.Login, "name": user.Name, "role": user.Role})
}

func NewHandler(cfg *config.Config, repo *repository.Repository, services *service.Services, asynqClient *asynq.Client, sm *state.Manager, notif notifier.Notifier) *Handler {
	return &Handler{
		security:    service.NewAdminSecurityService(repo, repo.AdminUser, cfg.MFAKeys),
		cfg:         cfg,
		repo:        repo,
		services:    services,
		asynqClient: asynqClient,
		state:       sm,
		notifier:    notif,
	}
}

func (h *Handler) HandleWebAdminLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httputil.RespondError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return
	}

	startEpoch := ""
	if h.r1Sessions != nil {
		p, err := h.currentRestorePolicy(r.Context())
		if err != nil {
			httputil.RespondError(w, 503, "restore_session_unavailable")
			return
		}
		startEpoch = p.Epoch
	}

	ip := httputil.GetRealIP(r)
	if !h.state.IncrementRateLimitContext(r.Context(), "admin_login:"+ip, 5, 1*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много попыток входа. Попробуйте через минуту.")
		return
	}

	var req struct {
		Login    string `json:"login"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
		return
	}

	login := strings.TrimSpace(req.Login)
	if login == "" || req.Password == "" {
		httputil.RespondError(w, http.StatusBadRequest, "Логин и пароль обязательны")
		return
	}

	ctx := r.Context()

	if !h.state.IncrementRateLimitContext(ctx, "admin_account:"+strings.ToLower(login), 10, 5*time.Minute) {
		httputil.RespondError(w, 429, "Слишком много попыток входа. Повторите позже.")
		return
	}
	adminUser, err := h.repo.AdminUser.GetByLogin(ctx, login)
	if err != nil || adminUser == nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Неверный логин или пароль")
		return
	}
	if h.cfg != nil && h.cfg.AdminServiceLogin != "" && adminUser.Login == h.cfg.AdminServiceLogin {
		httputil.RespondError(w, http.StatusUnauthorized, "Неверный логин или пароль")
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(adminUser.PasswordHash), []byte(req.Password)); err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Неверный логин или пароль")
		return
	}

	localPasswordOnly := false
	if h.cfg != nil && h.cfg.AdminMFAOptionalLocal {
		localPasswordOnly = req.Code == "" && adminUser.Role == "admin" && httputil.IsLoopbackClient(r)
	}
	// A missing factor must never turn password-only into a remote admin login,
	// including when the local development exception is disabled.
	mfaEnabled, mfaErr := h.security.Enabled(ctx, adminUser.ID)
	if mfaErr != nil {
		h.respondSecurityError(w, r, mfaErr)
		return
	}
	if !mfaEnabled && !localPasswordOnly {
		if h.r1Sessions == nil {
			httputil.RespondError(w, http.StatusForbidden, "Для входа сначала настройте двухфакторную аутентификацию с локального сервера")
			return
		}
		token, issueErr := h.issueAdminMFASetupSession(ctx, adminUser.ID, adminUser.Login, adminUser.Role, startEpoch)
		if issueErr != nil {
			httputil.RespondError(w, http.StatusServiceUnavailable, "Не удалось подготовить безопасную настройку 2FA")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "admin_token", Value: token, Path: "/api/admin", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: 600})
		w.Header().Set("Cache-Control", "no-store")
		httputil.RespondJSON(w, http.StatusOK, map[string]any{"success": true, "mfa_setup_required": true, "role": adminUser.Role, "name": adminUser.Name})
		return
	}
	if !localPasswordOnly {
		if err := h.security.VerifySecondFactor(ctx, adminUser.ID, req.Code); err != nil {
			if req.Code == "" && errors.Is(err, service.ErrSecondFactorRequired) {
				w.Header().Set("Cache-Control", "no-store")
				httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": false, "mfa_required": true})
			} else {
				h.respondSecurityError(w, r, err)
			}
			return
		}
	}
	token, errJwt := h.issueAdminSession(ctx, adminUser.ID, adminUser.Login, adminUser.Role, startEpoch, localPasswordOnly)
	if errJwt != nil {
		status := http.StatusInternalServerError
		if h.r1Sessions != nil {
			status = 503
		}
		httputil.RespondError(w, status, "Ошибка создания токена сессии")
		return
	}

	// SEC-03: Установка HttpOnly Cookie для сессии администратора
	cookie := &http.Cookie{
		Name:     "admin_token",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   86400, // 24 часа
	}
	http.SetCookie(w, cookie)
	if scoped, cookieErr := r.Cookie("admin_token"); cookieErr == nil {
		if claims, claimsErr := auth.ValidateJWT(scoped.Value, h.cfg.JWTAdminSecret); claimsErr == nil && claims.MFASetupOnly {
			http.SetCookie(w, &http.Cookie{Name: "admin_token", Value: "", Path: "/api/admin", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		}
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"role":    adminUser.Role,
		"name":    adminUser.Name,
	})
}

func (h *Handler) HandleWebAdminLogout(w http.ResponseWriter, r *http.Request) {
	if _, e := r.Cookie("admin_token"); e != nil && h.cfg != nil {
		serviceToken, claims, ok := middleware.AdminServiceBearerClaims(r, h.cfg, h.cfg.JWTAdminSecret)
		if ok && h.repo != nil {
			if h.r1Sessions != nil {
				policy, policyErr := h.currentRestorePolicy(r.Context())
				if policyErr != nil {
					httputil.RespondError(w, http.StatusUnauthorized, "Сеанс недействителен")
					return
				}
				if _, policyErr = policy.ValidateAdmin(serviceToken, h.cfg.JWTAdminSecret, h.r1AuthNow()); policyErr != nil {
					httputil.RespondError(w, http.StatusUnauthorized, "Сеанс недействителен")
					return
				}
			}
			adminUser, lookupErr := h.repo.AdminUser.GetByID(r.Context(), claims.ID)
			if lookupErr != nil || adminUser == nil || adminUser.Login != h.cfg.AdminServiceLogin || adminUser.Role != "admin" {
				httputil.RespondError(w, http.StatusUnauthorized, "Сеанс недействителен")
				return
			}
			revoke := func() error {
				if h.r1Sessions != nil {
					if h.r1Revocations == nil {
						return auth.ErrRestoreSession
					}
					return h.r1Revocations.Logout(r.Context(), "admin", serviceToken)
				}
				return h.repo.RevokeSession(r.Context(), serviceToken, claims.ExpiresAt.Time)
			}
			if err := revoke(); err != nil {
				httputil.RespondError(w, 503, "Не удалось отозвать токен. Повторите попытку.")
				return
			}
			httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true, "revoked": true})
			return
		}
	}
	if current, e := r.Cookie("admin_token"); e == nil {
		if claims, e := auth.ValidateJWT(current.Value, h.cfg.JWTAdminSecret); e == nil && claims.ExpiresAt != nil {
			revoke := func() error {
				if h.r1Sessions != nil {
					if h.r1Revocations == nil {
						return auth.ErrRestoreSession
					}
					return h.r1Revocations.Logout(r.Context(), "admin", current.Value)
				}
				return h.repo.RevokeSession(r.Context(), current.Value, claims.ExpiresAt.Time)
			}
			if err := revoke(); err != nil {
				httputil.RespondError(w, 503, "Не удалось завершить сеанс. Повторите попытку.")
				return
			}
		}
	}

	cookie := &http.Cookie{
		Name:     "admin_token",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1, // Немедленное удаление
	}
	http.SetCookie(w, cookie)
	http.SetCookie(w, &http.Cookie{Name: "admin_token", Value: "", Path: "/api/admin", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
}
