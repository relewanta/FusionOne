package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

func (r *userRepo) GetAdminUsers(ctx context.Context, searchQuery string, limit, offset int, status ...string) ([]AdminUserView, int, error) {
	conditions := []string{}
	args := []interface{}{}
	q := strings.TrimSpace(strings.ToLower(searchQuery))
	if q != "" {
		conditions = append(conditions, `(LOWER(CAST(id AS TEXT)) LIKE $1 OR LOWER(CAST(telegram_id AS TEXT)) LIKE $1 OR LOWER(email) LIKE $1 OR LOWER(COALESCE(tg_username, '')) LIKE $1 OR LOWER(COALESCE(vpn_username, '')) LIKE $1)`)
		q = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
		args = append(args, "%"+q+"%")
	}
	if len(status) > 0 && status[0] == "active" {
		conditions = append(conditions, "is_active = TRUE AND expire_at > NOW()")
	}
	if len(status) > 0 && status[0] == "inactive" {
		conditions = append(conditions, "(is_active = FALSE OR expire_at IS NULL OR expire_at <= NOW())")
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}
	var total int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := `SELECT id, telegram_id, email, tg_username, vpn_username, expire_at, COALESCE(devices_count, 0), COALESCE(fraud_score, 0), tariff_id, is_active, owner_revision FROM users` + where + " ORDER BY created_at DESC, id DESC"
	if limit > 0 {
		query += fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
		args = append(args, limit, offset)
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	users := []AdminUserView{}
	for rows.Next() {
		var u AdminUserView
		var tgName, vpnName sql.NullString
		if err := rows.Scan(&u.ID, &u.TelegramID, &u.Email, &tgName, &vpnName, &u.ExpireAt, &u.Devices, &u.FraudScore, &u.TariffID, &u.IsActive, &u.OwnerRevision); err != nil {
			return nil, 0, err
		}
		u.TgUsername = tgName.String
		u.VPNUsername = vpnName.String
		users = append(users, u)
	}
	return users, total, rows.Err()
}

func (r *userRepo) GetUserHistory(ctx context.Context, userID uuid.UUID) ([]UserHistoryItem, error) {
	// Теперь транзакций нет. Берем историю из платежей и логов.
	query := `
		SELECT 'finance' as type, 'payment' as action, 'Оплата: ' || target_tariff as description, amount, created_at
		FROM payments WHERE user_id = $1 AND status IN ('paid', 'fulfilled')
		UNION ALL
		SELECT 'log' as type, action, description, 0.0::DOUBLE PRECISION as amount, created_at
		FROM user_logs WHERE user_id = $1
 UNION ALL
 SELECT 'log','legal_accepted','Приняты условия; редакция: ' || COALESCE(document_refs->>'revision','—') || '; канал: ' || CASE source WHEN 'web' THEN 'сайт' WHEN 'bot' THEN 'бот' ELSE 'Mini App' END,0.0::DOUBLE PRECISION,accepted_at FROM user_legal_acceptances WHERE user_id=$1
 UNION ALL
 SELECT 'log','trial_activation_pending','Активация пробного доступа: ' || CASE WHEN error_code='configuration' THEN 'ошибка настройки' WHEN attempts=0 THEN 'в очереди' ELSE 'повторная попытка' END || '; попыток: ' || attempts::TEXT || CASE WHEN last_error<>'' THEN '; '||last_error ELSE '' END,0.0::DOUBLE PRECISION,COALESCE(last_attempt_at,next_attempt_at) FROM initial_benefit_pending WHERE user_id=$1
        ORDER BY created_at DESC
	`
	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var history []UserHistoryItem
	for rows.Next() {
		var item UserHistoryItem
		if err := rows.Scan(&item.Type, &item.Action, &item.Description, &item.Amount, &item.CreatedAt); err != nil {
			return nil, err
		}
		history = append(history, item)
	}
	return history, rows.Err()
}

func (r *userRepo) GetActiveUsersBatch(ctx context.Context, lastSerial int, limit int) ([]UserBatchItem, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT id, serial_id, telegram_id, email FROM users WHERE is_active = TRUE AND serial_id > $1 AND EXISTS(SELECT 1 FROM notification_preferences p WHERE p.user_id=users.id AND p.marketing AND p.marketing_consent_at IS NOT NULL) ORDER BY serial_id ASC LIMIT $2", lastSerial, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []UserBatchItem
	for rows.Next() {
		var u UserBatchItem
		if err := rows.Scan(&u.ID, &u.SerialID, &u.TelegramID, &u.Email); err == nil {
			users = append(users, u)
		}
	}
	return users, rows.Err()
}

func (r *userRepo) DeactivateUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, "UPDATE users SET access_state='disabled',disabled_reason='explicit_deactivate' WHERE id = $1", userID)
	return err
}
