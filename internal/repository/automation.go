package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

type AutomationRule struct {
	ID               int    `json:"id"`
	Name             string `json:"name"`
	ConditionType    string `json:"condition_type"`
	ConditionValue   int    `json:"condition_value"`
	ActionType       string `json:"action_type"`
	ActionValue      int    `json:"action_value"`
	NotificationText string `json:"notification_text"`
	IsActive         bool   `json:"is_active"`
}

type AutomationRepository interface {
	GetActiveRules(ctx context.Context) ([]AutomationRule, error)
	ListAll(ctx context.Context) ([]AutomationRule, error)
	Create(ctx context.Context, rule *AutomationRule) error
	Update(ctx context.Context, rule *AutomationRule) error
	Delete(ctx context.Context, id int) error
	GetEligibleUsersForRule(ctx context.Context, ruleID int, inactivityDays int, limit int) ([]uuid.UUID, error)
	RecordExecution(ctx context.Context, ruleID int, userID uuid.UUID) error
}

type automationRepo struct {
	db DBTX
}

func (r *automationRepo) GetActiveRules(ctx context.Context) ([]AutomationRule, error) {
	query := `
		SELECT id, name, condition_type, condition_value, action_type, action_value, COALESCE(notification_text, ''), is_active 
		FROM automation_rules 
		WHERE is_active = TRUE
	`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []AutomationRule
	for rows.Next() {
		var rule AutomationRule
		if err := rows.Scan(&rule.ID, &rule.Name, &rule.ConditionType, &rule.ConditionValue, &rule.ActionType, &rule.ActionValue, &rule.NotificationText, &rule.IsActive); err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (r *automationRepo) ListAll(ctx context.Context) ([]AutomationRule, error) {
	query := `
		SELECT id, name, condition_type, condition_value, action_type, action_value, COALESCE(notification_text, ''), is_active 
		FROM automation_rules 
		ORDER BY id ASC
	`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []AutomationRule
	for rows.Next() {
		var rule AutomationRule
		if err := rows.Scan(&rule.ID, &rule.Name, &rule.ConditionType, &rule.ConditionValue, &rule.ActionType, &rule.ActionValue, &rule.NotificationText, &rule.IsActive); err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (r *automationRepo) Create(ctx context.Context, rule *AutomationRule) error {
	query := `
		INSERT INTO automation_rules (name, condition_type, condition_value, action_type, action_value, notification_text, is_active, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`
	return r.db.QueryRowContext(ctx, query, rule.Name, rule.ConditionType, rule.ConditionValue, rule.ActionType, rule.ActionValue, rule.NotificationText, rule.IsActive, time.Now().UTC()).Scan(&rule.ID)
}

func (r *automationRepo) Update(ctx context.Context, rule *AutomationRule) error {
	query := `
		UPDATE automation_rules 
		SET name = $1, condition_type = $2, condition_value = $3, action_type = $4, action_value = $5, notification_text = $6, is_active = $7
		WHERE id = $8
	`
	_, err := r.db.ExecContext(ctx, query, rule.Name, rule.ConditionType, rule.ConditionValue, rule.ActionType, rule.ActionValue, rule.NotificationText, rule.IsActive, rule.ID)
	return err
}

func (r *automationRepo) Delete(ctx context.Context, id int) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM automation_rules WHERE id = $1", id)
	return err
}

func (r *automationRepo) GetEligibleUsersForRule(ctx context.Context, ruleID int, inactivityDays int, limit int) ([]uuid.UUID, error) {
	query := `
		SELECT id FROM users
		WHERE is_active = TRUE
		AND EXISTS(SELECT 1 FROM notification_preferences np WHERE np.user_id=users.id AND np.marketing AND np.marketing_consent_at IS NOT NULL)
		AND (expire_at < NOW() - INTERVAL '1 day' * $1 OR EXISTS(SELECT 1 FROM automation_pending ap WHERE ap.user_id=users.id AND ap.rule_id=$2))
		AND NOT EXISTS (
			SELECT 1 FROM automation_executions 
			WHERE user_id = users.id AND rule_id = $2
		)
		LIMIT $3
	`
	rows, err := r.db.QueryContext(ctx, query, inactivityDays, ruleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err == nil {
			users = append(users, id)
		}
	}
	return users, rows.Err()
}

func (r *automationRepo) RecordExecution(ctx context.Context, ruleID int, userID uuid.UUID) error {
	query := `
		WITH finished AS (INSERT INTO automation_executions (rule_id,user_id,executed_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING RETURNING rule_id,user_id) DELETE FROM automation_pending p USING finished f WHERE p.rule_id=f.rule_id AND p.user_id=f.user_id
	`
	res, err := r.db.ExecContext(ctx, query, ruleID, userID, time.Now().UTC())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
