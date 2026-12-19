package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

func (r *userRepo) MergeAccounts(ctx context.Context, primaryID, secondaryID uuid.UUID) error {
	if primaryID == secondaryID {
		return nil
	}

	// SEC-15: Сортировка UUID для строгого порядка блокировки (Защита от Deadlock в PostgreSQL)
	id1, id2 := primaryID, secondaryID
	if id1.String() > id2.String() {
		id1, id2 = id2, id1
	}

	// 1. Блокируем аккаунты в отсортированном порядке
	var dummy int
	err := r.db.QueryRowContext(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", id1).Scan(&dummy)
	if err != nil {
		return fmt.Errorf("ошибка блокировки user 1: %w", err)
	}

	err = r.db.QueryRowContext(ctx, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", id2).Scan(&dummy)
	if err != nil {
		return fmt.Errorf("ошибка блокировки user 2: %w", err)
	}

	// 2. Извлекаем данные Primary
	var pDevices, pScheduled int
	var pExpire sql.NullTime
	var pTgID sql.NullInt64
	var pTgName, pEmail, pWebToken sql.NullString
	var pOnboarding bool
	var pTariffID uuid.NullUUID

	err = r.db.QueryRowContext(ctx, `
		SELECT COALESCE(devices_count, 0), scheduled_device_limit, expire_at, telegram_id, tg_username, email, web_token, onboarding_completed, tariff_id 
		FROM users WHERE id = $1`, primaryID).
		Scan(&pDevices, &pScheduled, &pExpire, &pTgID, &pTgName, &pEmail, &pWebToken, &pOnboarding, &pTariffID)
	if err != nil {
		return fmt.Errorf("ошибка чтения primary user: %w", err)
	}

	// 3. Извлекаем данные Secondary
	var sDevices, sScheduled int
	var sExpire sql.NullTime
	var sTgID sql.NullInt64
	var sTgName, sEmail, sWebToken sql.NullString
	var sOnboarding bool
	var sTariffID uuid.NullUUID

	err = r.db.QueryRowContext(ctx, `
		SELECT COALESCE(devices_count, 0), scheduled_device_limit, expire_at, telegram_id, tg_username, email, web_token, onboarding_completed, tariff_id 
		FROM users WHERE id = $1`, secondaryID).
		Scan(&sDevices, &sScheduled, &sExpire, &sTgID, &sTgName, &sEmail, &sWebToken, &sOnboarding, &sTariffID)
	if err != nil {
		return fmt.Errorf("ошибка чтения secondary user: %w", err)
	}
	// Each login identity is unique. Merging two different identities of the
	// same kind would silently delete the secondary user's way of signing in.
	if pTgID.Valid && sTgID.Valid && pTgID.Int64 != sTgID.Int64 {
		return fmt.Errorf("у аккаунтов разные Telegram: %w", ErrIdentityConflict)
	}
	if pEmail.Valid && pEmail.String != "" && sEmail.Valid && sEmail.String != "" && pEmail.String != sEmail.String {
		return fmt.Errorf("у аккаунтов разные адреса email: %w", ErrIdentityConflict)
	}
	if _,err:=r.db.ExecContext(ctx,`SELECT merge_promo_discount($1,$2)`,primaryID,secondaryID);err!=nil{return fmt.Errorf("проверка промокодов при объединении: %w",err)}

	// 4. Вычисляем новые значения (БЕЗ суммирования дней - защита от фарма)
	newDevicesCount := pDevices
	if sDevices > newDevicesCount {
		newDevicesCount = sDevices
	}

	newScheduled := pScheduled
	if sScheduled > newScheduled {
		newScheduled = sScheduled
	}

	now := time.Now().UTC()
	pHasSub := pExpire.Valid && pExpire.Time.After(now)
	sHasSub := sExpire.Valid && sExpire.Time.After(now)

	if pHasSub && sHasSub && pTariffID.Valid && sTariffID.Valid {
		return fmt.Errorf("на обоих аккаунтах действует платная подписка: обратитесь в поддержку для объединения с сохранением оплаченного остатка")
	}
	var newExpireAt time.Time
	if pHasSub && sHasSub {
		if pExpire.Time.After(sExpire.Time) {
			newExpireAt = pExpire.Time
		} else {
			newExpireAt = sExpire.Time
		}
	} else if pHasSub {
		newExpireAt = pExpire.Time
	} else if sHasSub {
		newExpireAt = sExpire.Time
	}

	newTariffID := pTariffID
	if !pTariffID.Valid && sTariffID.Valid {
		newTariffID = sTariffID
	}

	newTgID := pTgID
	newTgName := pTgName
	if !pTgID.Valid && sTgID.Valid {
		newTgID = sTgID
		newTgName = sTgName
	}

	newEmail := pEmail
	if !pEmail.Valid && sEmail.Valid {
		newEmail = sEmail
	}

	newWebToken := pWebToken
	if (!pWebToken.Valid || pWebToken.String == "") && (sWebToken.Valid && sWebToken.String != "") {
		newWebToken = sWebToken
	}

	newOnboarding := pOnboarding || sOnboarding

	// Close only the secondary open thread when both exist; all history remains accessible.
	if _, err := r.db.ExecContext(ctx, `UPDATE tickets SET status='closed' WHERE user_id=$2 AND status='open' AND EXISTS(SELECT 1 FROM tickets WHERE user_id=$1 AND status='open')`, primaryID, secondaryID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO subscription_aliases(token,user_id) SELECT token,$1 FROM combined_subscriptions WHERE user_id=$2 ON CONFLICT(token) DO UPDATE SET user_id=EXCLUDED.user_id`, primaryID, secondaryID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE subscription_aliases SET user_id=$1 WHERE user_id=$2`, primaryID, secondaryID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE support_notifications SET user_id=$1 WHERE user_id=$2`, primaryID, secondaryID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO support_read_cursors(ticket_id,viewer,message_id) SELECT ticket_id,$1,message_id FROM support_read_cursors WHERE viewer=$2 ON CONFLICT(ticket_id,viewer) DO UPDATE SET message_id=GREATEST(support_read_cursors.message_id,EXCLUDED.message_id)`, "user:"+primaryID.String(), "user:"+secondaryID.String()); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM support_read_cursors WHERE viewer=$1`, "user:"+secondaryID.String()); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO mailing_deliveries(mailing_id,user_id,status,delivered_at) SELECT mailing_id,$1,status,delivered_at FROM mailing_deliveries WHERE user_id=$2 ON CONFLICT(mailing_id,user_id) DO UPDATE SET status=CASE WHEN mailing_deliveries.status='sent' OR EXCLUDED.status='sent' THEN 'sent' ELSE 'blocked' END,delivered_at=GREATEST(mailing_deliveries.delivered_at,EXCLUDED.delivered_at)`, primaryID, secondaryID); err != nil {
		return err
	}
	// 5. ПЕРЕНОСИМ СВЯЗИ (Foreign Keys)
	if _, err := r.db.ExecContext(ctx, `SELECT merge_customer_preferences($1,$2)`, primaryID, secondaryID); err != nil {
		return err
	}
	queries := []string{
		"UPDATE tickets SET user_id = $1 WHERE user_id = $2",
		"UPDATE ticket_messages SET sender_id = $1 WHERE sender_id = $2 AND sender_type = 'user'",
		"UPDATE payments SET user_id = $1 WHERE user_id = $2",
		"UPDATE notification_outbox SET user_id = $1 WHERE user_id = $2",
		"UPDATE notification_consent_events SET user_id = $1 WHERE user_id = $2",
		"UPDATE checkout_attempts SET user_id = $1 WHERE user_id = $2",
		"UPDATE user_logs SET user_id = $1 WHERE user_id = $2",
	}

	for _, q := range queries {
		if _, err := r.db.ExecContext(ctx, q, primaryID, secondaryID.String()); err != nil {
			return fmt.Errorf("ошибка переноса связей: %w", err)
		}
	}

	// Перенос бонусов
	insertBenefitsQuery := `
		INSERT INTO user_benefits (user_id, benefit_type, reason, days_added, granted_at)
		SELECT $1, benefit_type, reason, days_added, granted_at 
		FROM user_benefits 
		WHERE user_id = $2
		ON CONFLICT DO NOTHING
	`
	if _, err := r.db.ExecContext(ctx, insertBenefitsQuery, primaryID, secondaryID); err != nil {
		return fmt.Errorf("ошибка переноса бонусов: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, "DELETE FROM user_benefits WHERE user_id = $1", secondaryID); err != nil {
		return fmt.Errorf("ошибка очистки старых бонусов: %w", err)
	}

	// Перенос автоматизаций
	insertAutomationsQuery := `
		INSERT INTO automation_executions (rule_id, user_id, executed_at)
		SELECT rule_id, $1, executed_at 
		FROM automation_executions 
		WHERE user_id = $2
		ON CONFLICT (rule_id, user_id) DO NOTHING
	`
	if _, err := r.db.ExecContext(ctx, insertAutomationsQuery, primaryID, secondaryID); err != nil {
		return fmt.Errorf("ошибка переноса автоматизаций: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, "DELETE FROM automation_executions WHERE user_id = $1", secondaryID); err != nil {
		return fmt.Errorf("ошибка очистки старых автоматизаций: %w", err)
	}

	// Перенос промокодов
	insertPromosQuery := `
		INSERT INTO user_promocodes (user_id, code, activated_at)
		SELECT $1, code, activated_at 
		FROM user_promocodes 
		WHERE user_id = $2
		ON CONFLICT (user_id, code) DO NOTHING
	`
	if _, err := r.db.ExecContext(ctx, insertPromosQuery, primaryID, secondaryID); err != nil {
		return fmt.Errorf("ошибка переноса промокодов: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, "DELETE FROM user_promocodes WHERE user_id = $1", secondaryID); err != nil {
		return fmt.Errorf("ошибка очистки старых промокодов: %w", err)
	}

	// Preserve paid bypass balances and their panel identities during account linking.
	var bypassAccounts int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bypass_accounts WHERE user_id IN ($1,$2)", primaryID, secondaryID).Scan(&bypassAccounts); err != nil {
		return err
	}
	if bypassAccounts > 1 {
		return fmt.Errorf("оба аккаунта имеют обходной трафик: обратитесь в поддержку для объединения без потери баланса")
	}
	if bypassAccounts == 1 {
		if _, err := r.db.ExecContext(ctx, "UPDATE bypass_accounts SET user_id=$1,dirty=TRUE WHERE user_id=$2", primaryID, secondaryID); err != nil {
			return err
		}
		if _, err := r.db.ExecContext(ctx, "UPDATE bypass_grants SET user_id=$1 WHERE user_id=$2", primaryID, secondaryID); err != nil {
			return err
		}
	}

	if _, err := r.db.ExecContext(ctx, `INSERT INTO vpn_cleanup(username,next_attempt_at) SELECT vpn_username,NOW()+INTERVAL '45 seconds' FROM users WHERE id=$1 AND COALESCE(vpn_username,'')<>'' AND vpn_username IS DISTINCT FROM (SELECT vpn_username FROM users WHERE id=$2) ON CONFLICT DO NOTHING`, secondaryID, primaryID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE users SET entitled_squads=(SELECT entitled_squads FROM users WHERE id=$2) WHERE id=$1 AND entitled_squads IS NULL`, primaryID, secondaryID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `SELECT merge_onboarding_state($1,$2)`, primaryID, secondaryID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO automation_pending(rule_id,user_id) SELECT p.rule_id,$1 FROM automation_pending p WHERE p.user_id=$2 AND NOT EXISTS(SELECT 1 FROM automation_executions e WHERE e.rule_id=p.rule_id AND e.user_id=$1) ON CONFLICT DO NOTHING`, primaryID, secondaryID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO support_upload_usage(user_id,day,bytes) SELECT $1,day,bytes FROM support_upload_usage WHERE user_id=$2 ON CONFLICT(user_id,day) DO UPDATE SET bytes=support_upload_usage.bytes+EXCLUDED.bytes`, primaryID, secondaryID); err != nil {
		return err
	}
	// 6. УДАЛЯЕМ SECONDARY ПОЛЬЗОВАТЕЛЯ
	_, err = r.db.ExecContext(ctx, "DELETE FROM users WHERE id = $1", secondaryID)
	if err != nil {
		return fmt.Errorf("ошибка удаления secondary user: %w", err)
	}

	// 7. ОБНОВЛЯЕМ PRIMARY ПОЛЬЗОВАТЕЛЯ
	updateQuery := `
		UPDATE users SET 
			devices_count = $1,
			scheduled_device_limit = $2,
			expire_at = $3,
			telegram_id = $4,
			tg_username = $5,
			email = $6,
			web_token = $7,
			onboarding_completed = $8,
			tariff_id = $9
		WHERE id = $10
	`
	var expArg interface{}
	if !newExpireAt.IsZero() {
		expArg = newExpireAt
	}

	var webTokenArg interface{}
	if newWebToken.Valid && newWebToken.String != "" {
		webTokenArg = newWebToken.String
	}

	var tariffArg interface{}
	if newTariffID.Valid {
		tariffArg = newTariffID.UUID
	}

	_, err = r.db.ExecContext(ctx, updateQuery,
		newDevicesCount, newScheduled, expArg, newTgID, newTgName, newEmail, webTokenArg, newOnboarding, tariffArg, primaryID,
	)
	if err != nil {
		return fmt.Errorf("ошибка обновления primary user: %w", err)
	}

	// 8. ЛОГИРУЕМ СЛИЯНИЕ
	logDesc := fmt.Sprintf("Объединение аккаунтов. Поглощен UUID: %s", secondaryID.String())
	_, _ = r.db.ExecContext(ctx, "INSERT INTO user_logs (user_id, action, description, created_at) VALUES ($1, $2, $3, $4)", primaryID, "account_merge", logDesc, time.Now().UTC())

	return nil
}
