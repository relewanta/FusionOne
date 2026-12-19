package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"remnawave-fusion/internal/http/supportupload"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/applinks"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/supportbudget"
)

func (h *Handler) resolveUserID(ctx context.Context, claims *auth.UserClaims) (uuid.UUID, error) {
	if claims == nil {
		return uuid.Nil, errors.New("unauthorized")
	}
	u, err := h.repo.User.GetByID(ctx, claims.UserID)
	if err == nil && u != nil {
		return u.ID, nil
	}
	// A signed session identifies one UUID. A mutable email must never redirect
	// an old session to a different account after linking, deletion, or a DB error.
	return uuid.Nil, errors.New("user not found")
}

func (h *Handler) HandleGetMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	view, err := h.services.User.GetProfileView(r.Context(), userID)
	if err != nil {
		slog.Error("GetProfileView failed", "user_id", userID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки профиля")
		return
	}

	settings, err := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
	if err != nil {
		httputil.RespondError(w, 503, "Настройки временно недоступны")
		return
	}
	accepted, err := h.repo.HasLegalAcceptance(r.Context(), userID, settings.LegalVersion())
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось проверить принятие условий")
		return
	}
	view.User.AgreementsAccepted = accepted
	pending, err := h.repo.InitialTrialState(r.Context(), userID)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось проверить активацию доступа")
		return
	}
	view.TrialStatus = pending.Status
	view.TrialPending = pending.Status != ""
	if view.TrialPending && !view.HasBought {
		view.HasActiveVPN = false
		view.DaysLeft = 0
	}
	if view.HasActiveVPN {
		view.TrialPending = false
		view.TrialStatus = "active"
	}
	if !accepted || (view.TrialPending && !view.HasBought) {
		view.User.SubscriptionURL = ""
		view.User.AppLinks = nil
	}
	w.Header().Set("Cache-Control", "no-store, private")
	if view.User.SubscriptionURL != "" {
		view.User.AppLinks = make(map[string]applinks.Link)
		for _, app := range settings.VpnApps {
			if applinks.Scheme(app.ID, app.Scheme) == "" {
				continue
			}
			link, err := applinks.Build(app.ID, app.Scheme, view.User.SubscriptionURL, app.EncryptedLinks, settings.AppName)
			if err != nil {
				// Never silently substitute plaintext when encrypted imports were requested.
				// Keep billing and support usable if just one app cannot encode its URL.
				view.User.AppLinks[app.ID] = applinks.Link{Encrypted: app.EncryptedLinks, Error: "Не удалось подготовить ссылку для этого приложения. Обратитесь в поддержку."}
				continue
			}
			view.User.AppLinks[app.ID] = link
		}
	}
	httputil.RespondJSON(w, http.StatusOK, view)
}

// ДОБАВЛЕНО: Эндпоинт для принятия правил и выдачи триала из Mini App
func (h *Handler) HandleAcceptAgreements(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	var request struct {
		Version string `json:"version"`
		Source  string `json:"source"`
	}
	if httputil.DecodeJSON(r, w, &request, 1024) != nil {
		httputil.RespondError(w, 400, "Подтвердите редакцию условий")
		return
	}
	if h.state != nil && !h.state.IncrementRateLimit("consent:"+userID.String(), 10, time.Minute) {
		httputil.RespondError(w, 429, "Слишком много подтверждений. Подождите минуту.")
		return
	}
	if request.Source == "" {
		request.Source = "web"
	}
	if request.Source != "web" && request.Source != "miniapp" {
		httputil.RespondError(w, 400, "Неверный источник подтверждения")
		return
	}
	err = h.services.Onboarding.Accept(r.Context(), userID, request.Version, request.Source)
	if errors.Is(err, service.ErrDocumentsUnavailable) {
		httputil.RespondError(w, 503, err.Error())
		return
	}
	if errors.Is(err, service.ErrLegalVersionChanged) {
		httputil.RespondError(w, 409, err.Error())
		return
	}
	if err != nil {
		slog.Error("Record consent failed", "user_id", userID, "error", err)
		httputil.RespondError(w, 503, "Не удалось сохранить подтверждение. Попробуйте снова.")
		return
	}
	pending, err := h.repo.HasPendingTrial(r.Context(), userID)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось проверить активацию")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true, "trial_pending": pending})
}

func (h *Handler) HandleCompleteOnboarding(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	if err := h.repo.User.CompleteOnboarding(r.Context(), userID); err != nil {
		slog.Error("CompleteOnboarding failed", "user_id", userID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка завершения онбординга")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (h *Handler) HandlePay(w http.ResponseWriter, r *http.Request) {
	if h.rejectLegacyPurchase(w) {
		return
	}
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	ip := httputil.GetRealIP(r)
	if h.state != nil && !h.state.IncrementRateLimit("pay_ip:"+ip, 5, 1*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много попыток оплаты. Подождите минуту.")
		return
	}

	var req struct {
		TariffID string `json:"tariff_id"`
		// Devices — выбранное число устройств (слайдер в Mini App). 0/не передано = как раньше.
		Devices int `json:"devices"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный формат запроса")
		return
	}

	tID, err := uuid.Parse(req.TariffID)
	if err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный ID тарифа")
		return
	}

	botName := h.getBotUsername()
	res, err := h.services.Billing.CreateSubscriptionInvoiceForDevices(r.Context(), h.payManager, userID, claims.Email, botName, tID, req.Devices)
	if err != nil {
		var reserved *repository.ReservedDiscountError
		if errors.As(err, &reserved) {
			httputil.RespondError(w, http.StatusConflict, reserved.Error())
			return
		}
		if errors.Is(err, service.ErrInvalidDevices) {
			httputil.RespondError(w, http.StatusBadRequest, "Неверное количество устройств")
			return
		}
		slog.Error("CreateSubscriptionInvoice failed", "user_id", userID.String(), "tariff_id", tID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка создания счета на оплату")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, res)
}

func (h *Handler) HandlePromo(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	ip := httputil.GetRealIP(r)
	if h.state != nil {
		if !h.state.IncrementRateLimit("promo_ip:"+ip, 10, 1*time.Minute) ||
			!h.state.IncrementRateLimit("promo_user:"+userID.String(), 5, 1*time.Minute) {

			_ = h.services.Fraud.LogSuspiciousActivity(r.Context(), userID, "promo_bruteforce", "Перебор промокодов. Лимит превышен для IP: "+ip, 20)
			httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много попыток ввода промокода. Подождите минуту.")
			return
		}
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный формат запроса")
		return
	}

	res, msgKey, err := h.services.User.ActivatePromo(r.Context(), userID, req.Code)
	if err != nil {
		msg := "Промокод не найден, истек или уже использован"
		switch msgKey {
		case "bot.other.promo_not_found":
			msg = "Промокод не найден. Проверьте написание."
		case "bot.other.promo_expired":
			msg = "Срок действия промокода закончился."
		case "bot.other.promo_limit":
			msg = "Лимит активаций промокода исчерпан."
		case "bot.other.promo_used":
			msg = "Вы уже использовали этот промокод."
		case "bot.other.promo_new_only":
			msg = "Промокод доступен только новым клиентам, без оплат и пробного доступа."
		case "bot.other.promo_err":
			msg = "Не удалось применить промокод. Попробуйте позже."
		default:
			if msgKey != "" && !strings.HasPrefix(msgKey, "bot.") {
				msg = msgKey
			}
		}
		httputil.RespondError(w, http.StatusBadRequest, msg)
		return
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"type":    res.Type,
		"value":   res.Value,
	})
}

func (h *Handler) HandleGetDevices(w http.ResponseWriter, r *http.Request) {
	if h.r1Quotes != nil || h.r1Devices != nil {
		h.HandleR1DeviceRegistry(w, r)
		return
	}
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	devices, limit, err := h.services.Device.GetUserDevices(r.Context(), userID)
	if err != nil {
		slog.Error("GetUserDevices failed", "user_id", userID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки списка устройств")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]interface{}{
		"devices": devices,
		"limit":   limit,
	})
}

func (h *Handler) HandleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	if h.r1Quotes != nil || h.r1Devices != nil {
		httputil.RespondJSON(w, 409, map[string]string{"code": "canonical_registry_required", "error": "Выберите устройство в общем списке."})
		return
	}
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	hwid := r.PathValue("hwid")
	if hwid == "" {
		httputil.RespondError(w, http.StatusBadRequest, "Missing hwid")
		return
	}

	err = h.services.Device.UnbindHWID(r.Context(), userID, hwid)
	if err != nil {
		if strings.Contains(err.Error(), "не принадлежит вам") {
			httputil.RespondError(w, http.StatusForbidden, "Устройство не найдено или не принадлежит вам")
			return
		}
		slog.Error("UnbindHWID failed", "user_id", userID.String(), "hwid", hwid, "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка отвязки устройства")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (h *Handler) HandleBuyDevice(w http.ResponseWriter, r *http.Request) {
	if h.rejectLegacyPurchase(w) {
		return
	}
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	ip := httputil.GetRealIP(r)
	if h.state != nil && !h.state.IncrementRateLimit("buydev_ip:"+ip, 5, 1*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много попыток. Подождите минуту.")
		return
	}

	botName := h.getBotUsername()
	res, err := h.services.Billing.CreateDeviceInvoice(r.Context(), h.payManager, userID, claims.Email, botName)
	if err != nil {
		slog.Error("CreateDeviceInvoice failed", "user_id", userID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка создания счета на устройство")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, res)
}

func (h *Handler) HandleGetSupportMessages(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	w.Header().Set("Cache-Control", "no-store, private")
	before, parseErr := strconv.Atoi(r.URL.Query().Get("before_id"))
	if r.URL.Query().Get("before_id") != "" && (parseErr != nil || before < 1) {
		httputil.RespondError(w, 400, "Неверный курсор сообщений")
		return
	}
	msgs, more, err := h.repo.SupportMessagesPage(r.Context(), &userID, "", before)
	w.Header().Set("X-Support-Has-More", strconv.FormatBool(more))
	if err != nil {
		slog.Error("GetTicketMessages failed", "user_id", userID, "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки сообщений")
		return
	}
	if msgs == nil {
		msgs = []repository.TicketMessage{}
	}
	for i := range msgs {
		if msgs[i].MediaFileID != "" && !strings.HasPrefix(msgs[i].MediaFileID, "http") {
			msgs[i].MediaFileID = "/api/files/" + msgs[i].MediaFileID
		}
	}
	httputil.RespondJSON(w, http.StatusOK, msgs)
}

func (h *Handler) HandleSendSupportMessage(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	ip := httputil.GetRealIP(r)
	if h.state != nil && !h.state.IncrementRateLimit("support_msg_ip:"+ip, 15, 1*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много сообщений. Пожалуйста, подождите.")
		return
	}

	var text, fileName, contentType string
	var fileBytes []byte

	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		release, ok := middleware.AcquireSupportUploadContext(w, r)
		if !ok {
			return
		}
		defer release()
		r.Body = http.MaxBytesReader(w, r.Body, service.SupportMultipartLimit)
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			httputil.RespondError(w, http.StatusBadRequest, "Ошибка чтения файла")
			return
		}
		defer r.MultipartForm.RemoveAll()
		text = strings.TrimSpace(r.FormValue("text"))
		file, header, errFile := r.FormFile("file")
		if errFile == nil && file != nil {
			defer file.Close()
			fileName = header.Filename
			var releaseMemory func()
			var ok bool
			fileBytes, contentType, releaseMemory, ok = supportupload.Read(w, r, file, header)
			if !ok {
				return
			}
			defer releaseMemory()

		}
	} else {
		var jsonReq struct {
			Text string `json:"text"`
		}
		if err := httputil.DecodeJSON(r, w, &jsonReq, 1<<20); err != nil {
			httputil.RespondError(w, 400, "Неверный формат сообщения")
			return
		}
		text = strings.TrimSpace(jsonReq.Text)
	}

	if err := service.ValidateSupportMessage(text, fileBytes, contentType); err != nil {
		httputil.RespondError(w, 400, err.Error())
		return
	}
	requestID := r.Header.Get("Idempotency-Key")
	if requestID != "" {
		if _, err := uuid.Parse(requestID); err != nil {
			httputil.RespondError(w, 400, "Неверный ключ отправки")
			return
		}
	}
	if err := h.services.Support.ProcessWebUserMessage(r.Context(), userID, text, fileBytes, fileName, contentType, requestID); err != nil {
		if errors.Is(err, repository.ErrSupportUploadQuota) || errors.Is(err, repository.ErrSupportRate) || errors.Is(err, supportbudget.ErrBusy) {
			w.Header().Set("Retry-After", "5")
			httputil.RespondError(w, 429, "Достигнут лимит вложений. Повторите позже.")
			return
		}
		slog.Error("ProcessWebUserMessage failed", "user_id", userID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка отправки сообщения")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]any{
		"success":    true,
		"attachment": h.repo.SupportAttachmentSummary(r.Context(), "user", userID.String(), requestID, int64(len(fileBytes))),
		"message":    h.repo.SupportMessageForRequest(r.Context(), "user", userID.String(), requestID),
	})
}

// HandleLinkEmailSend отправляет код подтверждения на email, который пользователь Mini App хочет привязать.
func (h *Handler) HandleLinkEmailSend(w http.ResponseWriter, r *http.Request) {
	if h.r1Sessions != nil {
		h.handleRestoreEmailSend(w, r)
		return
	}
	claims := middleware.GetUserClaims(r.Context())
	if _, err := h.resolveUserID(r.Context(), claims); err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	var req struct {
		Email string `json:"email"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный формат запроса")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || !strings.Contains(email, "@") {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный email")
		return
	}

	ip := httputil.GetRealIP(r)
	if !h.state.IncrementRateLimit("link_email_ip:"+ip, 5, 5*time.Minute) ||
		!h.state.IncrementRateLimit("link_email:"+email, 3, 5*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много запросов кода. Подождите пару минут.")
		return
	}

	if err := h.services.Auth.SendOTP(r.Context(), email); err != nil {
		slog.Error("Failed to send link-email OTP", "email", email, "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка отправки кода на почту")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
}

// HandleLinkEmailVerify проверяет код и привязывает email к текущему аккаунту.
// Identity другого существующего аккаунта требует поддержки; автоматического merge нет.
// Ошибки неверного кода отдаём как 400, а не 401: на 401 клиент Mini App перезагружает страницу.
func (h *Handler) HandleLinkEmailVerify(w http.ResponseWriter, r *http.Request) {
	if h.r1Sessions != nil {
		h.handleRestoreEmailVerify(w, r)
		return
	}
	claims := middleware.GetUserClaims(r.Context())
	userID, err := h.resolveUserID(r.Context(), claims)
	if err != nil {
		httputil.RespondError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	ip := httputil.GetRealIP(r)
	if !h.state.IncrementRateLimit("link_email_verify_ip:"+ip, 15, 5*time.Minute) {
		httputil.RespondError(w, http.StatusTooManyRequests, "Слишком много попыток. Подождите 5 минут.")
		return
	}

	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Неверный формат запроса")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	code := strings.TrimSpace(req.Code)

	ok, err := h.services.Auth.VerifyOTP(r.Context(), email, code)
	if !ok || err != nil {
		msg := "Неверный или устаревший код"
		if err != nil {
			msg = err.Error()
		}
		httputil.RespondError(w, http.StatusBadRequest, msg)
		return
	}

	msg, err := h.services.AccountLink.ProcessEmailLink(r.Context(), userID, email)
	if err != nil {
		if errors.Is(err, repository.ErrIdentityConflict) {
			httputil.RespondError(w, http.StatusConflict, "У аккаунтов уже есть разные способы входа. Обратитесь в поддержку: автоматическое объединение может привести к потере доступа.")
			return
		}
		slog.Error("ProcessEmailLink failed", "user_id", userID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Не удалось привязать email")
		return
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]interface{}{"success": true, "message": msg})
}

func (h *Handler) HandleSupportState(w http.ResponseWriter, r *http.Request) {
	userID, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Нужна авторизация")
		return
	}
	w.Header().Set("Cache-Control", "no-store, private")
	state, err := h.repo.UserSupportState(r.Context(), userID)
	if err != nil {
		httputil.RespondError(w, 500, "Не удалось проверить ответы поддержки")
		return
	}
	httputil.RespondJSON(w, 200, state)
}
func (h *Handler) HandleSupportRead(w http.ResponseWriter, r *http.Request) {
	userID, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Нужна авторизация")
		return
	}
	var req struct {
		Through int `json:"through_id"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1024); err != nil || req.Through < 1 {
		httputil.RespondError(w, 400, "Неверный курсор сообщений")
		return
	}
	if err := h.repo.ReadUserSupport(r.Context(), userID, req.Through); err != nil {
		httputil.RespondError(w, 500, "Не удалось отметить ответы прочитанными")
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
