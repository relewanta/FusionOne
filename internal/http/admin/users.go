package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"remnawave-fusion/internal/middleware"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/utils"
)

func (h *Handler) HandleWebAdminUsers(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "all"
	}
	if utf8.RuneCountInString(q) > 256 || (status != "all" && status != "active" && status != "inactive") {
		httputil.RespondError(w, 400, "Проверьте поисковый запрос и статус клиента")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	if page > 100000 {
		httputil.RespondError(w, 400, "Слишком большой номер страницы")
		return
	}
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	offset := (page - 1) * limit

	usersList, total, err := h.repo.User.GetAdminUsers(r.Context(), q, limit, offset, status)
	if err != nil {
		slog.Error("GetAdminUsers failed", "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки списка клиентов")
		return
	}

	var users []map[string]any
	for _, u := range usersList {
		devices := u.Devices
		if devices == 0 {
			devices = 3
		}

		var tgID int64
		if u.TelegramID.Valid {
			tgID = u.TelegramID.Int64
		}

		tariffIDStr := ""
		if u.TariffID.Valid {
			tariffIDStr = u.TariffID.UUID.String()
		}

		revision, err := repository.OwnerUserListRevision(u)
		if err != nil {
			httputil.RespondError(w, 503, "Не удалось загрузить revision пользователя")
			return
		}
		users = append(users, map[string]any{
			"id":           u.ID.String(),
			"revision":     revision,
			"telegram_id":  tgID,
			"email":        u.Email.String,
			"username":     u.TgUsername,
			"vpn_username": u.VPNUsername,
			"expire_at":    nullableExpiry(u.ExpireAt),
			"is_active":    u.IsActive,
			"devices":      devices,
			"fraud_score":  u.FraudScore,
			"tariff_id":    tariffIDStr,
		})
	}
	if users == nil {
		users = []map[string]any{}
	}

	httputil.RespondJSON(w, http.StatusOK, map[string]any{"data": users, "total": total, "page": page, "limit": limit})
}

// SEC-20: Отделяем БД от VPN вызовов и делаем откат при сбое сети
func (h *Handler) HandleWebAdminAddDays(w http.ResponseWriter, r *http.Request) {
	if h.r1Sources != nil {
		h.r1Sources.AddDays(w, r)
		return
	}
	var req struct {
		UserID           string          `json:"user_id"`
		Days             int             `json:"days"`
		Reason           string          `json:"reason"`
		ExpectedExpireAt json.RawMessage `json:"expected_expire_at"`
		ExpectedRevision string          `json:"expected_revision"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 4096); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	uid, err := uuid.Parse(req.UserID)
	if err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	if uid == uuid.Nil || req.Days == 0 || req.Days < -3650 || req.Days > 3650 || (strings.TrimSpace(req.Reason) == "" || utf8.RuneCountInString(req.Reason) > 500) {
		httputil.RespondError(w, 400, "Укажите ненулевое целое число дней от −3650 до 3650 и причину до 500 символов")
		return
	}
	if !requireOwnerRevision(w, req.ExpectedRevision) {
		return
	}
	setAuditSubject(r, uid.String())
	u, err := h.repo.User.GetByID(r.Context(), uid)
	if err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Пользователь не найден")
		return
	}

	if len(req.ExpectedExpireAt) > 0 {
		var expected *time.Time
		if err := json.Unmarshal(req.ExpectedExpireAt, &expected); err != nil {
			httputil.RespondError(w, 400, "Неверный ожидаемый срок подписки")
			return
		}
		if (expected == nil) != (!u.ExpireAt.Valid) || (expected != nil && !expected.Equal(u.ExpireAt.Time)) {
			httputil.RespondError(w, 409, "Подписка изменилась. Обновите карточку клиента перед повтором.")
			return
		}
	}
	change, err := h.repo.ApplyOwnerUserAccess(r.Context(), uid, req.ExpectedRevision, "days", req.Days, time.Now().UTC())
	if errors.Is(err, repository.ErrOwnerOperationConflict) {
		httputil.RespondError(w, 409, "Подписка изменилась. Обновите карточку клиента.")
		return
	}
	if ownerMutationDenied(w, err) {
		return
	}
	if err != nil {
		slog.Error("UpdateExpireAt failed", "user_id", uid.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Подписка изменилась или не удалось сохранить данные. Обновите карточку.")
		return
	}

	newExpire := change.AfterExpiry.Time
	// Синхронизируем с VPN
	if err := h.services.VPN.SyncSubscription(r.Context(), uid); err != nil {
		// ROLLBACK при недоступности VPN-панели
		compensated, compErr := h.compensateUserChange(r, uid, change)
		slog.Error("Admin AddDays VPN sync failed", "user_id", uid.String(), "compensated", compensated, "compensation_failed", compErr != nil, "operation_id", change.OperationID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Панель не подтвердила изменение срока. Обновите карточку клиента перед повтором.")
		return
	}

	_ = h.repo.User.LogAction(r.Context(), uid, "admin_add_days", adminReason(r, strconv.Itoa(req.Days)+" дн.", req.Reason))

	if h.notifier != nil {
		var msg string
		if req.Days > 0 {
			msg = "🎉 <b>Вам начислено " + strconv.Itoa(req.Days) + " " + utils.GetDaysWord(req.Days) + " подписки!</b>\nСрок подписки: до " + newExpire.Format("02.01.2006")
		} else if req.Days < 0 {
			msg = "⚠️ <b>Срок вашей подписки был изменен администратором.</b>\nНовый срок: до " + newExpire.Format("02.01.2006")
		}
		if msg != "" {
			_ = h.notifier.Send(r.Context(), uid, msg)
		}
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]any{"success": true, "expire_at": newExpire, "devices": change.AfterDevices, "revision": change.Revision, "operation_id": change.OperationID.String()})
}

func (h *Handler) HandleWebAdminSetDevices(w http.ResponseWriter, r *http.Request) {
	if h.r1Sources != nil {
		h.r1Sources.SetDevices(w, r)
		return
	}
	var req struct {
		UserID           string `json:"user_id"`
		Devices          int    `json:"devices"`
		Reason           string `json:"reason"`
		ExpectedDevices  *int   `json:"expected_devices"`
		ExpectedRevision string `json:"expected_revision"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 4096); err != nil {
		httputil.RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	uid, err := uuid.Parse(req.UserID)
	if err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	if uid == uuid.Nil || req.Devices < 1 || req.Devices > repository.MaxTariffDevices || (strings.TrimSpace(req.Reason) == "" || utf8.RuneCountInString(req.Reason) > 500) {
		httputil.RespondError(w, 400, "Лимит устройств: от 1 до 10; причина — до 500 символов")
		return
	}
	if !requireOwnerRevision(w, req.ExpectedRevision) {
		return
	}
	setAuditSubject(r, uid.String())
	u, err := h.repo.User.GetByID(r.Context(), uid)
	if err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "Пользователь не найден")
		return
	}
	oldDevices := u.DevicesCount
	effective := oldDevices
	if effective == 0 {
		effective = 3
	}
	if req.ExpectedDevices != nil && *req.ExpectedDevices != effective {
		httputil.RespondError(w, 409, "Лимит изменился. Обновите карточку клиента перед повтором.")
		return
	}

	change, err := h.repo.ApplyOwnerUserAccess(r.Context(), uid, req.ExpectedRevision, "devices", req.Devices, time.Now().UTC())
	if errors.Is(err, repository.ErrOwnerOperationConflict) {
		httputil.RespondError(w, 409, "Лимит изменился. Обновите карточку клиента.")
		return
	}
	if ownerMutationDenied(w, err) {
		return
	}
	if err != nil {
		slog.Error("SetDevicesCount failed", "user_id", uid.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка обновления в БД")
		return
	}

	// Синхронизируем с удаленной VPN-панелью
	if err := h.services.VPN.SyncDeviceCount(r.Context(), uid); err != nil {
		// ROLLBACK при недоступности VPN
		compensated, compErr := h.compensateUserChange(r, uid, change)
		slog.Error("VPN panel sync failed", "user_id", uid.String(), "compensated", compensated, "compensation_failed", compErr != nil, "operation_id", change.OperationID.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Панель не подтвердила лимит устройств. Обновите карточку клиента перед повтором.")
		return
	}

	_ = h.repo.User.LogAction(r.Context(), uid, "admin_set_devices", adminReason(r, strconv.Itoa(req.Devices)+" устр.", req.Reason))

	if h.notifier != nil {
		msg := "📱 <b>Администратор изменил ваш лимит устройств на " + strconv.Itoa(req.Devices) + ".</b>"
		_ = h.notifier.Send(r.Context(), uid, msg)
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]any{"success": true, "devices": change.AfterDevices, "expire_at": nullableExpiry(change.AfterExpiry), "revision": change.Revision, "operation_id": change.OperationID.String()})
}

func (h *Handler) HandleWebAdminUserHistory(w http.ResponseWriter, r *http.Request) {
	userIDStr := r.URL.Query().Get("user_id")
	if userIDStr == "" {
		userIDStr = r.URL.Query().Get("tg_id")
	}
	if userIDStr == "" {
		httputil.RespondError(w, http.StatusBadRequest, "user_id is required")
		return
	}
	uid, err := uuid.Parse(userIDStr)
	if err != nil {
		httputil.RespondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	history, err := h.repo.User.GetUserHistory(r.Context(), uid)
	if err != nil {
		slog.Error("GetUserHistory failed", "user_id", uid.String(), "error", err)
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка загрузки истории")
		return
	}
	if history == nil {
		history = []repository.UserHistoryItem{}
	}
	httputil.RespondJSON(w, http.StatusOK, history)
}

func nullableExpiry(expiry sql.NullTime) any {
	if !expiry.Valid {
		return nil
	}
	return expiry.Time
}
func adminReason(r *http.Request, value, reason string) string {
	actor := "администратор"
	if claims := middleware.GetAdminClaims(r.Context()); claims != nil {
		actor = claims.Login
	}
	return fmt.Sprintf("%s · %s · %s", value, actor, strings.TrimSpace(reason))
}

func (h *Handler) compensateUserChange(r *http.Request, id uuid.UUID, change repository.OwnerUserChange) (bool, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	return h.repo.CompensateOwnerUserAccess(ctx, id, change)
}
