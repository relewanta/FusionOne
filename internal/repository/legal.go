package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
)

func LegalVersion(terms, rules, privacy, revision string) string {
	raw, _ := json.Marshal([]string{terms, rules, privacy, revision})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}
func (s AppSettings) LegalVersion() string {
	return LegalVersion(s.TermsUrl, s.RulesUrl, s.PrivacyUrl, s.LegalRevision)
}
func (s AppSettings) DocumentsReady() bool { return s.TermsUrl != "" && s.PrivacyUrl != "" }
func (r *Repository) HasLegalAcceptance(ctx context.Context, id uuid.UUID, version string) (bool, error) {
	var accepted bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM user_legal_acceptances WHERE user_id=$1 AND version=$2)`, id, version).Scan(&accepted)
	return accepted, err
}
func (r *Repository) RecordLegalAcceptance(ctx context.Context, id uuid.UUID, version, source string, refs map[string]string, days, devices int, bypassBytes int64) error {
	if source != "web" && source != "miniapp" && source != "bot" {
		return errors.New("invalid consent source")
	}
	data, err := json.Marshal(refs)
	if err != nil {
		return err
	}
	return r.WithTx(ctx, func(tx *Repository) error {
		var previous bool
		if err := tx.db.QueryRowContext(ctx, `SELECT COALESCE(agreements_accepted,FALSE) OR EXISTS(SELECT 1 FROM user_legal_acceptances WHERE user_id=$1) FROM users WHERE id=$1 FOR UPDATE`, id).Scan(&previous); err != nil {
			return err
		}
		if _, err := tx.db.ExecContext(ctx, `INSERT INTO user_legal_acceptances(user_id,version,source,document_refs) VALUES($1,$2,$3,$4) ON CONFLICT(user_id,version) DO NOTHING`, id, version, source, string(data)); err != nil {
			return err
		}
		if _, err := tx.db.ExecContext(ctx, `UPDATE users SET agreements_accepted=TRUE,agreements_accepted_at=NOW(),agreements_version=$2,agreements_document_refs=$3 WHERE id=$1 AND agreements_version IS DISTINCT FROM $2`, id, version, string(data)); err != nil {
			return err
		}
		if !previous && days > 0 {
			_, err := tx.db.ExecContext(ctx, `INSERT INTO initial_benefit_pending(user_id,days,devices,bypass_bytes) SELECT $1,$2,$3,$4 WHERE NOT EXISTS(SELECT 1 FROM user_benefits WHERE user_id=$1 AND benefit_type='initial_trial') AND NOT EXISTS(SELECT 1 FROM payments WHERE user_id=$1 AND status IN ('paid','provisioning','fulfilled')) AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND tariff_id IS NULL) ON CONFLICT DO NOTHING`, id, days, devices, bypassBytes)
			return err
		}
		return nil
	})
}

type TrialState struct {
	BypassBytes int64  `json:"bypass_bytes"`
	Status      string `json:"status"`
	Days        int    `json:"days"`
	Devices     int    `json:"devices"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"last_error,omitempty"`
	ErrorCode   string `json:"error_code,omitempty"`
}

func (r *Repository) InitialTrialState(ctx context.Context, id uuid.UUID) (TrialState, error) {
	var state TrialState
	err := r.db.QueryRowContext(ctx, `SELECT days,devices,attempts,last_error,error_code,bypass_bytes FROM initial_benefit_pending WHERE user_id=$1`, id).Scan(&state.Days, &state.Devices, &state.Attempts, &state.LastError, &state.ErrorCode, &state.BypassBytes)
	if err == sql.ErrNoRows {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.Status = "pending"
	if state.Attempts > 0 {
		state.Status = "retrying"
		if state.ErrorCode == "configuration" {
			state.Status = "configuration_error"
		}
	}
	return state, nil
}
func (r *Repository) HasPendingTrial(ctx context.Context, id uuid.UUID) (bool, error) {
	s, e := r.InitialTrialState(ctx, id)
	return s.Status != "", e
}
func (r *Repository) FinishInitialBenefit(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM initial_benefit_pending WHERE user_id=$1`, id)
	return err
}
func (r *Repository) FailInitialBenefit(ctx context.Context, id uuid.UUID, reason, code string) error {
	if len(reason) > 2000 {
		reason = reason[:2000]
	}
	_, err := r.db.ExecContext(ctx, `UPDATE initial_benefit_pending SET attempts=attempts+1,last_error=$2,error_code=$3 WHERE user_id=$1`, id, reason, code)
	return err
}
func (r *Repository) ClaimInitialBenefit(ctx context.Context) (uuid.UUID, int, error) {
	var id uuid.UUID
	var days int
	err := r.db.QueryRowContext(ctx, `WITH candidate AS(SELECT user_id FROM initial_benefit_pending WHERE next_attempt_at<=NOW() ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED) UPDATE initial_benefit_pending p SET next_attempt_at=NOW()+INTERVAL '1 minute',last_attempt_at=NOW() FROM candidate c WHERE p.user_id=c.user_id RETURNING p.user_id,p.days`).Scan(&id, &days)
	if err == sql.ErrNoRows {
		return uuid.Nil, 0, nil
	}
	return id, days, err
}

type LegalAcceptance struct {
	Version    string          `json:"version"`
	Source     string          `json:"source"`
	AcceptedAt string          `json:"accepted_at"`
	Documents  json.RawMessage `json:"documents"`
}

func (r *Repository) LegalHistory(ctx context.Context, id uuid.UUID) ([]LegalAcceptance, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT version,source,to_char(accepted_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),document_refs FROM user_legal_acceptances WHERE user_id=$1 ORDER BY accepted_at DESC,id DESC LIMIT 100`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []LegalAcceptance{}
	for rows.Next() {
		var a LegalAcceptance
		if err := rows.Scan(&a.Version, &a.Source, &a.AcceptedAt, &a.Documents); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func (r *Repository) HasPaidAccess(ctx context.Context, id uuid.UUID) (bool, error) {
	var paid bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM payments WHERE user_id=$1 AND status IN ('paid','provisioning','fulfilled'))`, id).Scan(&paid)
	return paid, err
}
