package admin

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"net/http"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/recovery"
	"strconv"
	"strings"
	"time"

	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

func (h *Handler) HandleWebAdminStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.services.Stats.GetAdminStats(r.Context())
	if err != nil {
		slog.Error("GetAdminStats failed", "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка получения статистики")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, stats)
}

func (h *Handler) HandleWebAdminPromos(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if r.Method == http.MethodDelete {
		code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
		if !promoCodePattern.MatchString(code) {
			httputil.RespondError(w, 400, "Неверный промокод")
			return
		}
		revision := deleteOwnerRevision(r)
		if !requireOwnerRevision(w, revision) {
			return
		}
		if code != "" {
			if err := h.repo.DisableOwnerPromo(ctx, code, revision); err != nil {
				if ownerMutationDenied(w, err) {
					return
				}
				if errors.Is(err, repository.ErrPromoScopeConflict) {
					httputil.RespondError(w, 409, err.Error())
					return
				}
				slog.Error("Failed to delete promo", "code", code, "error", err)
				if errors.Is(err, sql.ErrNoRows) {
					httputil.RespondError(w, 404, "Промокод не найден")
				} else {
					httputil.RespondError(w, 500, "Не удалось отключить промокод")
				}
				return
			}
		}
		httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
		return
	}

	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		var req struct {
			Code       string   `json:"code"`
			Type       string   `json:"type"`
			Val        int      `json:"val"`
			Uses       int      `json:"uses"`
			ExpDays    int      `json:"exp_days"`
			OnlyNew    bool     `json:"only_new"`
			TariffIDs  []string `json:"tariff_ids"`
			AllTariffs bool     `json:"all_tariffs"`
			Revision   string   `json:"expected_revision"`
		}
		if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
			httputil.RespondError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.Code = strings.ToUpper(strings.TrimSpace(req.Code))
		if r.Method == http.MethodPut {
			ids, err := normalizePromoScope(req.AllTariffs, req.TariffIDs)
			if err != nil || !promoCodePattern.MatchString(req.Code) {
				httputil.RespondError(w, 400, "Укажите промокод, актуальную версию и разрешённые тарифы")
				return
			}
			if !requireOwnerRevision(w, req.Revision) {
				return
			}
			err = h.repo.UpdateOwnerPromoScope(ctx, req.Code, req.Revision, ids)
			if ownerMutationDenied(w, err) {
				return
			}
			if errors.Is(err, repository.ErrPromoScopeConflict) {
				httputil.RespondError(w, 409, err.Error())
				return
			}
			if errors.Is(err, sql.ErrNoRows) {
				httputil.RespondError(w, 404, "Промокод не найден")
				return
			}
			if errors.Is(err, repository.ErrPromoScopeInvalid) {
				httputil.RespondError(w, 400, "Выберите существующие тарифы для скидки")
				return
			}
			if err != nil {
				slog.Error("Update promo scope failed", "error", err)
				httputil.RespondError(w, 500, "Не удалось сохранить тарифы промокода. Обновите список и повторите.")
				return
			}
			httputil.RespondJSON(w, 200, map[string]bool{"success": true})
			return
		}
		if !promoCodePattern.MatchString(req.Code) || (req.Type != "days" && req.Type != "discount") || req.Val <= 0 || (req.Type == "discount" && req.Val > 99) || (req.Type == "days" && req.Val > 3650) || req.Uses < 1 || req.Uses > 1000000 || req.ExpDays < 1 || req.ExpDays > 3650 {
			httputil.RespondError(w, http.StatusBadRequest, "Заполните все обязательные поля корректно")
			return
		}
		var ids []string
		if req.Type == "discount" {
			var err error
			ids, err = normalizePromoScope(req.AllTariffs, req.TariffIDs)
			if err != nil {
				httputil.RespondError(w, 400, err.Error())
				return
			}
		} else if req.AllTariffs || len(req.TariffIDs) > 0 {
			httputil.RespondError(w, 400, "Ограничения тарифов задаются только для скидки на оплату")
			return
		}

		exp := time.Now().UTC().AddDate(0, 0, req.ExpDays)
		p := &repository.Promocode{
			Code:        strings.ToUpper(strings.TrimSpace(req.Code)),
			PromoType:   req.Type,
			RewardValue: float64(req.Val),
			MaxUses:     req.Uses,
			ExpiresAt:   sql.NullTime{Time: exp, Valid: true},
			OnlyNew:     req.OnlyNew,
			TariffIDs:   ids,
		}
		err := h.repo.CreateOwnerPromo(ctx, p)
		if ownerMutationDenied(w, err) {
			return
		}
		if err != nil {
			if errors.Is(err, repository.ErrPromoScopeInvalid) {
				httputil.RespondError(w, 400, "Выберите существующие тарифы для скидки")
				return
			}
			slog.Error("Failed to create promo", "code", req.Code, "error", err)
			var dbError *pq.Error
			if errors.As(err, &dbError) && dbError.Code == "23505" {
				httputil.RespondError(w, 409, "Промокод уже существует")
			} else {
				httputil.RespondError(w, 500, "Ошибка создания промокода")
			}
			return
		}
		httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
		return
	}

	if r.Method == http.MethodGet {
		list, err := h.repo.Promocode.ListAll(ctx)
		if err != nil {
			slog.Error("ListAll promos failed", "error", err)
			httputil.RespondError(w, http.StatusInternalServerError, "Ошибка получения промокодов")
			return
		}
		status := r.URL.Query().Get("status")
		if status == "" {
			status = "active"
		}
		if status != "active" && status != "all" && status != "expired" {
			httputil.RespondError(w, 400, "Неверный фильтр промокодов")
			return
		}
		now := time.Now().UTC()
		var promos []map[string]any
		for _, p := range list {
			isActive := (!p.ExpiresAt.Valid || p.ExpiresAt.Time.After(now)) && p.CurrentUses < p.MaxUses
			if status == "all" || (status == "active" && isActive) || (status != "active" && status != "all" && !isActive) {
				revision, err := h.repo.OwnerPromoRevision(ctx, &p)
				if err != nil {
					httputil.RespondError(w, 503, "Не удалось загрузить revision промокода")
					return
				}
				promos = append(promos, map[string]any{
					"code":         p.Code,
					"promo_type":   p.PromoType,
					"reward_value": int(p.RewardValue),
					"current_uses": p.CurrentUses,
					"max_uses":     p.MaxUses,
					"expires_at":   nullableExpiry(p.ExpiresAt),
					"only_new":     p.OnlyNew,
					"is_active":    isActive,
					"tariff_ids":   p.TariffIDs,
					"all_tariffs":  len(p.TariffIDs) == 0,
					"revision":     revision,
				})
			}
		}

		if promos == nil {
			promos = []map[string]any{}
		}

		httputil.RespondJSON(w, http.StatusOK, promos)
	}
}

func (h *Handler) HandleWebAdminMailing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httputil.RespondError(w, 405, "Метод не поддерживается")
		return
	}
	var req struct {
		Text      string `json:"text"`
		Buttons   string `json:"buttons"`
		RequestID string `json:"request_id"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 32768); err != nil {
		httputil.RespondError(w, 400, "Неверный формат рассылки")
		return
	}
	cleanText, cleanButtons, key, err := PrepareOwnerMailing(req.Text, req.Buttons, req.RequestID)
	if err != nil {
		httputil.RespondError(w, 400, err.Error())
		return
	}
	req.Text, req.Buttons = cleanText, cleanButtons
	if h.asynqClient == nil {
		httputil.RespondError(w, 503, "Очередь рассылки временно недоступна")
		return
	}
	record, err := h.repo.CreateOwnerMailing(r.Context(), key, req.Text, req.Buttons)
	if ownerMutationDenied(w, err) {
		return
	}
	if errors.Is(err, repository.ErrMailingRequestConflict) {
		httputil.RespondError(w, 409, "Этот черновик уже отправлен с другим содержимым. Обновите историю рассылок.")
		return
	}
	if err != nil {
		httputil.RespondError(w, 500, "Не удалось сохранить рассылку")
		return
	}
	setAuditSubject(r, strconv.Itoa(record.ID))
	if err := h.enqueueAdminMailing(r.Context(), record); err != nil {
		slog.Error("Enqueue mailing failed", "mailing_id", record.ID, "error", err)
		httputil.RespondError(w, 503, "Рассылка сохранена, но очередь не подтвердила приём. Повторите тот же запрос; новая рассылка создана не будет.")
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "mailing_id": record.ID})
}

// PrepareOwnerMailing shares the established validation and normalization
// contract with the canonical ingress adapter.
func PrepareOwnerMailing(text, buttons, requestID string) (string, string, uuid.UUID, error) {
	text, buttons = strings.TrimSpace(text), strings.TrimSpace(buttons)
	if err := validateMailing(text, buttons); err != nil {
		return "", "", uuid.Nil, err
	}
	clean, err := normalizeMailingHTML(text)
	if err != nil || strings.TrimSpace(clean) == "" {
		return "", "", uuid.Nil, errors.New("В сообщении не осталось поддерживаемого текста или разметки")
	}
	key, err := mailingKey(requestID)
	if err != nil {
		return "", "", uuid.Nil, errors.New("Неверный идентификатор рассылки")
	}
	return clean, buttons, key, nil
}

func (h *Handler) HandleWebAdminSettingsGet(w http.ResponseWriter, r *http.Request) {
	st, err := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
	if err != nil {
		slog.Error("Load settings failed", "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка получения настроек")
		return
	}
	record := h.settingsResponse(st)
	record.Revision, err = h.repo.OwnerRecordRevision(r.Context(), "settings", "singleton", record.Revision)
	if err != nil {
		httputil.RespondError(w, 503, "Не удалось загрузить revision настроек")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, record)
}

func (h *Handler) HandleWebAdminSettingsSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		repository.AppSettings
		ExpectedRevision string `json:"expected_revision"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateSettings(&req.AppSettings); err != nil {
		httputil.RespondError(w, 400, err.Error())
		return
	}
	if !requireOwnerRevision(w, req.ExpectedRevision) {
		return
	}
	req.LandingFAQText = repository.FAQBody(req.LandingFAQText)
	req.AccountFAQText = repository.FAQBody(req.AccountFAQText)
	appsJSON, _ := json.Marshal(req.VpnApps)
	settingsMap := map[string]string{
		"trial_tariff_id":           req.TrialTariffID,
		"trial_enabled":             strconv.FormatBool(req.TrialEnabled),
		"trial_days":                strconv.Itoa(req.TrialDays),
		"trial_devices":             strconv.Itoa(req.TrialDevices),
		"trial_bypass_gb":           strconv.Itoa(req.TrialBypassGB),
		"legal_revision":            req.LegalRevision,
		"landing_faq_text":          req.LandingFAQText,
		"account_faq_text":          req.AccountFAQText,
		"account_faq_enabled":       strconv.FormatBool(req.AccountFAQEnabled),
		"terms_url":                 req.TermsUrl,
		"rules_url":                 req.RulesUrl,
		"privacy_url":               req.PrivacyUrl,
		"app_name":                  req.AppName,
		"vpn_apps":                  string(appsJSON),
		"support_channel":           req.SupportChannel,
		"storage_backend":           req.StorageBackend,
		"support_media_max_days":    strconv.Itoa(req.SupportMediaMaxDays),
		"support_media_max_size_mb": strconv.Itoa(req.SupportMediaMaxSizeMB),
	}
	record := h.settingsResponse(req.AppSettings)
	err := h.repo.WithTx(r.Context(), func(repo *repository.Repository) error {
		// Serialize writers even if no settings rows existed yet.
		if err := repo.LockAdminSettings(r.Context()); err != nil {
			return err
		}
		if err := repo.LockOwnerSettings(r.Context()); err != nil {
			return err
		}
		current, err := repository.LoadSettings(r.Context(), repo.Settings, h.cfg)
		if err != nil {
			return err
		}
		before, err := repo.OwnerRecordRevision(r.Context(), "settings", "singleton", settingsRecord(current).Revision)
		if err != nil {
			return err
		}
		if req.ExpectedRevision != before {
			return errTariffConflict
		}
		if req.TrialEnabled {
			if err := repo.ValidateTrialBypass(r.Context(), int64(req.TrialBypassGB)*1000000000); err != nil {
				return err
			}
			if _, err := repo.TrialSquadsForUpdate(r.Context(), req.TrialTariffID); err != nil {
				return err
			}
		}
		if req.GuideArticles == nil {
			req.GuideArticles = current.GuideArticles
		}
		if err := repo.ValidateGuideImageReferences(r.Context(), req.GuideArticles); err != nil {
			return err
		}
		articlesJSON, err := json.Marshal(req.GuideArticles)
		if err != nil {
			return err
		}
		settingsMap["guide_articles"] = string(articlesJSON)
		if err := repo.Settings.SetMultiple(r.Context(), settingsMap); err != nil {
			return err
		}
		saved, err := repository.LoadSettings(r.Context(), repo.Settings, h.cfg)
		if err != nil {
			return err
		}
		record = h.settingsResponse(saved)
		record.Revision, err = repo.OwnerRecordRevision(r.Context(), "settings", "singleton", record.Revision)
		if err != nil {
			return err
		}
		return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "settings", SubjectID: "singleton", Action: "update", BeforeRevision: before, AfterRevision: record.Revision, ChangedFields: ownerChangedFields(current, saved, "trial_tariff_id", "trial_enabled", "trial_days", "trial_devices", "trial_bypass_gb", "legal_revision", "landing_faq_text", "account_faq_text", "account_faq_enabled", "terms_url", "rules_url", "privacy_url", "app_name", "vpn_apps", "support_channel", "storage_backend", "support_media_max_days", "support_media_max_size_mb", "guide_articles")})
	})
	if ownerMutationDenied(w, err) {
		return
	}
	var trialErr *repository.TrialConfigurationError
	if errors.As(err, &trialErr) {
		httputil.RespondError(w, 400, trialErr.Error())
		return
	}
	if errors.Is(err, repository.ErrGuideImageUnavailable) {
		httputil.RespondError(w, 409, "В инструкции есть удалённое или недоступное изображение. Уберите его ссылку из текста или загрузите картинку заново.")
		return
	}
	if errors.Is(err, errTariffConflict) {
		httputil.RespondError(w, 409, "Настройки изменились в другой вкладке. Загрузите сохранённую версию перед повтором.")
		return
	}
	if err != nil {
		slog.Error("Save settings failed", "error", err)
		httputil.RespondError(w, 500, "Не удалось сохранить настройки. Изменения отменены.")
		return
	}
	httputil.RespondJSON(w, 200, record)
}

func (h *Handler) HandleWebAdminSetLogo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LogoBase64       string `json:"logo_base64"`
		ExpectedRevision string `json:"expected_revision"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 5<<20); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	imageBytes, err := base64.StdEncoding.DecodeString(req.LogoBase64)
	if err != nil || len(imageBytes) == 0 || len(imageBytes) > 2<<20 {
		httputil.RespondError(w, 400, "Логотип: PNG или JPEG до 2 МБ")
		return
	}
	contentType := http.DetectContentType(imageBytes)
	if contentType != "image/png" && contentType != "image/jpeg" {
		httputil.RespondError(w, 400, "Допустимы только PNG и JPEG")
		return
	}
	decoded, _, err := image.DecodeConfig(bytes.NewReader(imageBytes))
	if err != nil || decoded.Width < 1 || decoded.Height < 1 || decoded.Width > 4096 || decoded.Height > 4096 {
		httputil.RespondError(w, 400, "Логотип должен быть корректным PNG/JPEG с размером до 4096×4096")
		return
	}
	if !requireOwnerRevision(w, req.ExpectedRevision) {
		return
	}
	var after string
	err = h.repo.WithTx(r.Context(), func(repo *repository.Repository) error {
		if err := repo.LockAdminSettings(r.Context()); err != nil {
			return err
		}
		if err := repo.LockOwnerSettings(r.Context()); err != nil {
			return err
		}
		current, err := repository.LoadSettings(r.Context(), repo.Settings, h.cfg)
		if err != nil {
			return err
		}
		before, err := repo.OwnerRecordRevision(r.Context(), "settings", "singleton", settingsRecord(current).Revision)
		if err != nil {
			return err
		}
		if before != req.ExpectedRevision {
			return repository.ErrOwnerOperationConflict
		}
		old, err := repo.Settings.Get(r.Context(), "app_logo")
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err = repo.Settings.Set(r.Context(), "app_logo", req.LogoBase64); err != nil {
			return err
		}
		if old != req.LogoBase64 {
			if err = repo.BumpOwnerConfigRevision(r.Context(), "settings"); err != nil {
				return err
			}
		}
		after, err = repo.OwnerRecordRevision(r.Context(), "settings", "singleton", settingsRecord(current).Revision)
		if err != nil {
			return err
		}
		fields := []string{}
		if old != req.LogoBase64 {
			fields = append(fields, "app_logo")
		}
		return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "settings", SubjectID: "singleton", Action: "update", BeforeRevision: before, AfterRevision: after, ChangedFields: fields})
	})
	if ownerMutationDenied(w, err) {
		return
	}
	if errors.Is(err, repository.ErrOwnerOperationConflict) {
		httputil.RespondError(w, 409, "Настройки изменились; обновите их перед загрузкой логотипа")
		return
	}
	if err != nil {
		httputil.RespondError(w, 500, "Не удалось сохранить логотип. Изменения отменены.")
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "revision": after})
}

func (h *Handler) HandleWebAdminTeam(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		list, err := h.repo.AdminUser.ListAll(r.Context())
		if err != nil {
			slog.Error("ListAll admin users failed", "error", err)
			httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки списка сотрудников")
			return
		}
		if list == nil {
			list = []repository.AdminUser{}
		}
		type teamRecord struct {
			repository.AdminUser
			Revision string `json:"revision"`
		}
		records := make([]teamRecord, 0, len(list))
		for _, u := range list {
			revision, err := h.repo.OwnerTeamRevision(r.Context(), u)
			if err != nil {
				httputil.RespondError(w, 503, "Не удалось загрузить revision сотрудника")
				return
			}
			records = append(records, teamRecord{u, revision})
		}
		httputil.RespondJSON(w, http.StatusOK, records)
		return
	}

	if r.Method == http.MethodPost {
		var req struct {
			Login      string `json:"login"`
			Password   string `json:"password"`
			Role       string `json:"role"`
			Name       string `json:"name"`
			TelegramID int64  `json:"telegram_id"`
		}
		if err := httputil.DecodeJSON(r, w, &req, 1<<20); err != nil {
			httputil.RespondError(w, http.StatusBadRequest, err.Error())
			return
		}

		setAuditSubject(r, "team:create")
		if err := h.services.Admin.CreateOwnerTeamMember(r.Context(), req.Login, req.Password, req.Role, req.Name, req.TelegramID); err != nil {
			if ownerMutationDenied(w, err) {
				return
			}
			slog.Error("CreateTeamMember failed", "error", err)
			var dbError *pq.Error
			if errors.As(err, &dbError) {
				if dbError.Code == "23505" {
					httputil.RespondError(w, 409, "Логин или Telegram ID уже используется")
				} else {
					httputil.RespondError(w, 500, "Не удалось создать сотрудника")
				}
				return
			}
			var validation *service.TeamValidationError
			if errors.As(err, &validation) {
				httputil.RespondError(w, 400, validation.Error())
			} else {
				httputil.RespondError(w, 500, "Не удалось создать сотрудника")
			}
			return
		}
		httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
		return
	}

	if r.Method == http.MethodDelete {
		id, err := strconv.Atoi(r.URL.Query().Get("id"))
		if err != nil || id <= 0 {
			httputil.RespondError(w, 400, "Неверный ID сотрудника")
			return
		}
		claims := middleware.GetAdminClaims(r.Context())
		if claims == nil {
			httputil.RespondError(w, 401, "Сеанс истёк")
			return
		}
		if id == claims.ID {
			httputil.RespondError(w, 409, "Собственную учётную запись удалить нельзя")
			return
		}
		revision := deleteOwnerRevision(r)
		if !requireOwnerRevision(w, revision) {
			return
		}
		remove := func() error {
			if h.r1Sessions != nil {
				if h.r1Revocations == nil {
					return auth.ErrRestoreSession
				}
				return h.r1Revocations.RemoveTeamMember(r.Context(), claims.ID, id, revision)
			}
			return h.repo.DeleteOwnerTeamMember(r.Context(), claims.ID, id, revision)
		}
		if err := remove(); err != nil {
			if errors.Is(err, recovery.ErrSecurityPending) || errors.Is(err, recovery.ErrSecurityResolution) || errors.Is(err, auth.ErrRestoreSession) {
				httputil.RespondError(w, 503, "Отзыв доступа требует проверки защиты восстановления")
				return
			}

			if ownerMutationDenied(w, err) {
				return
			}
			if errors.Is(err, repository.ErrOwnerOperationConflict) {
				httputil.RespondError(w, 409, "Сотрудник изменился; обновите список")
				return
			}
			if errors.Is(err, sql.ErrNoRows) {
				httputil.RespondError(w, 404, "Сотрудник не найден")
			} else if errors.Is(err, repository.ErrAdminAccessProtected) {
				httputil.RespondError(w, 409, "Нельзя удалить последнего администратора или использовать отозванный доступ")
			} else {
				httputil.RespondError(w, 500, "Не удалось отозвать доступ")
			}
			return
		}
		httputil.RespondJSON(w, 200, map[string]bool{"success": true})
		return
	}
	httputil.RespondError(w, 405, "Метод не поддерживается")
}

type adminSettingsRecord struct {
	repository.AppSettings
	Revision         string            `json:"revision"`
	IntegrationLinks *integrationLinks `json:"integration_links,omitempty"`
}

func settingsRecord(s repository.AppSettings) adminSettingsRecord {
	raw, _ := json.Marshal(s)
	sum := sha256.Sum256(raw)
	return adminSettingsRecord{AppSettings: s, Revision: hex.EncodeToString(sum[:])}
}
