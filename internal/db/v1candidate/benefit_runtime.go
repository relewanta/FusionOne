package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/service"
)

var ErrBenefitIneligible = errors.New("benefit_not_currently_eligible")
var ErrBenefitBudget = errors.New("benefit_rule_budget_exhausted_or_unconfigured")
var errTrialSuperseded = errors.New("initial_trial_superseded_by_paid")

// Implementations check current administrative session for configuration, and
// approved scope/budget for a grant, locally in THIS transaction. A replay must
// not reserve budget twice. No implicit monetary budget or public programme.
type BenefitRuntimeAuthority interface {
	AuthorizeBenefitConfiguration(context.Context, *sql.Tx, actor.Principal) error
	AuthorizeBenefitBudget(context.Context, *sql.Tx, actor.Principal, BenefitRequest, catalog.ServerPolicy, int64, bool) error
}
type BenefitConfiguration struct {
	LegalVersion string
	TrialEnabled bool
	TrialDays    int64
	Policy       catalog.ServerPolicy
}
type BenefitRule struct {
	ID, ExpectedRevision, InactivityDays, Days int64
	DailyLimitDays, AccountLimitDays           int64
	Name                                       string
	Active                                     bool
	Notification                               string
}
type UserNotificationPreferences struct {
	Reminders, Traffic, Support, Marketing bool
	Timezone                               string
	QuietHours                             bool
	QuietStart, QuietEnd                   int
}
type BenefitRuntime struct {
	strictLegal bool
	a           *PeriodAllocator
	grants      *Benefits
	authority   BenefitRuntimeAuthority
	workerID    string
	retry       time.Duration
}

func NewBenefitRuntime(a *PeriodAllocator, authority BenefitRuntimeAuthority, workerID string, retry time.Duration) (*BenefitRuntime, error) {
	if a == nil || authority == nil || !safeEvidenceRef.MatchString(workerID) || retry < time.Second || retry > 24*time.Hour {
		return nil, ErrBenefitSource
	}
	r := &BenefitRuntime{a: a, authority: authority, workerID: workerID, retry: retry}
	var err error
	r.grants, err = NewBenefits(a, r)
	return r, err
}

// Serving profile requires published recoverable bytes; the standalone
// constructor remains available for non-serving contract fixtures only.
func NewLegalBenefitRuntime(ctx context.Context, a *PeriodAllocator, authority BenefitRuntimeAuthority, workerID string, retry time.Duration) (*BenefitRuntime, error) {
	r, err := NewBenefitRuntime(a, authority, workerID, retry)
	if err != nil {
		return nil, err
	}
	if err = requireLegalHead(ctx, a.db, "", true); err != nil {
		return nil, err
	}
	r.strictLegal = true
	return r, nil
}
func (r *BenefitRuntime) Benefits() *Benefits { return r.grants }
func readBenefitConfiguration(ctx context.Context, tx *sql.Tx) (BenefitConfiguration, error) {
	var c BenefitConfiguration
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT legal_version,trial_enabled,trial_days,ordinary_policy FROM benefit_configuration WHERE singleton`).Scan(&c.LegalVersion, &c.TrialEnabled, &c.TrialDays, &raw)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(raw, &c.Policy)
	return c, err
}
func (r *BenefitRuntime) configure(ctx context.Context, command, reason, action string, detail any, fn func(*sql.Tx, time.Time) error) error {
	if !validCatalogID(command) || !safeEvidenceRef.MatchString(reason) || actor.FromContext(ctx).Authorize(actor.Owner, "") != nil {
		return actor.ErrForbidden
	}
	tx, err := r.a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Same global fence and lock order as grant/publication, before account locks.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		return err
	}
	if err = r.authority.AuthorizeBenefitConfiguration(ctx, tx, actor.FromContext(ctx)); err != nil {
		return err
	}
	now, err := r.a.transactionTime(ctx, tx)
	if err != nil {
		return err
	}
	if err = fn(tx, now); err != nil {
		return err
	}
	if err = refundAudit(ctx, tx, command, actor.FromContext(ctx).ID, reason, action, map[string]any{"command_id": command, "change": detail}, now); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *BenefitRuntime) Configure(ctx context.Context, command, reason string, expected int64, c BenefitConfiguration) error {
	if expected < 0 || !safeEvidenceRef.MatchString(c.LegalVersion) || c.TrialDays < 0 || c.TrialDays > 3650 || (c.TrialEnabled && c.TrialDays == 0) {
		return ErrBenefitSource
	}
	policy, err := catalog.NewPolicy(c.Policy)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(policy.Snapshot())
	if err != nil {
		return err
	}
	c.Policy = policy.Snapshot()
	return r.configure(ctx, command, reason, "benefit_configuration", map[string]any{"expected_revision": expected, "configuration": c}, func(tx *sql.Tx, now time.Time) error {
		if err := requireSafePolicy(ctx, tx, policy.Hash(), now); err != nil {
			return err
		}
		if err := requireLegalHead(ctx, tx, c.LegalVersion, r.strictLegal); err != nil {
			return service.ErrLegalVersionChanged
		}

		var result sql.Result
		var err error
		if expected == 0 {
			result, err = tx.ExecContext(ctx, `INSERT INTO benefit_configuration(singleton,revision,legal_version,trial_enabled,trial_days,ordinary_policy) VALUES(true,1,$1,$2,$3,$4) ON CONFLICT DO NOTHING`, c.LegalVersion, c.TrialEnabled, c.TrialDays, string(raw))
		} else {
			result, err = tx.ExecContext(ctx, `UPDATE benefit_configuration SET revision=revision+1,legal_version=$2,trial_enabled=$3,trial_days=$4,ordinary_policy=$5 WHERE singleton AND revision=$1`, expected, c.LegalVersion, c.TrialEnabled, c.TrialDays, string(raw))
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrAllocationResolution
		}
		// Preserve the existing disabled-trial behavior: no later re-enable can
		// resurrect an initial trial which was explicitly disabled while pending.
		if !c.TrialEnabled {
			_, err = tx.ExecContext(ctx, `UPDATE benefit_trials SET state='cancelled' WHERE state='pending'`)
		}
		return err
	})
}

// InitializePaidConsent configures the published legal version and current
// ordinary policy while leaving all free-trial issuance disabled.
func (r *BenefitRuntime) InitializePaidConsent(ctx context.Context, command, reason string) error {
	detail := map[string]any{"trial_enabled": false}
	return r.configure(ctx, command, reason, "paid_consent_initialized", detail, func(tx *sql.Tx, now time.Time) error {
		var version string
		if err := tx.QueryRowContext(ctx, `SELECT version FROM legal_current WHERE singleton FOR SHARE`).Scan(&version); err != nil {
			return err
		}
		if err := requireLegalHead(ctx, tx, version, true); err != nil {
			return err
		}
		var policy catalog.ServerPolicy
		var groups []byte
		if err := tx.QueryRowContext(ctx, `SELECT id::text,revision,included_devices,ordinary_policy FROM product_policy WHERE singleton FOR SHARE`).Scan(&policy.ID, &policy.Revision, &policy.IncludedDevices, &groups); err != nil {
			return err
		}
		var input struct {
			Squads []string `json:"squad_uuids"`
		}
		if err := strictCatalogJSON(groups, &input); err != nil {
			return err
		}
		policy.SquadUUIDs = input.Squads
		valid, err := catalog.NewPolicy(policy)
		if err != nil {
			return err
		}
		if err = requireSafePolicy(ctx, tx, valid.Hash(), now); err != nil {
			return err
		}
		detail["legal_version"] = version
		detail["policy_hash"] = valid.Hash()
		raw, err := json.Marshal(valid.Snapshot())
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO benefit_configuration(singleton,revision,legal_version,trial_enabled,trial_days,ordinary_policy) VALUES(true,1,$1,false,0,$2) ON CONFLICT DO NOTHING`, version, string(raw))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrBenefitSource
		}
		// A missing benefit configuration cannot safely consume older pending
		// trials. When the owner initializes paid consent, keep trials disabled
		// and retire those stale requests in the same transaction so they cannot
		// block initialization or become grantable later.
		_, err = tx.ExecContext(ctx, `UPDATE benefit_trials SET state='cancelled' WHERE state='pending'`)
		return err
	})
}
func (r *BenefitRuntime) ConfigureRule(ctx context.Context, command, reason string, v BenefitRule) error {
	if v.ID <= 0 || v.ExpectedRevision < 0 || v.InactivityDays < 0 || v.InactivityDays > 3650 || v.Days <= 0 || v.Days > 3650 || !utf8.ValidString(v.Name) || utf8.RuneCountInString(v.Name) < 1 || utf8.RuneCountInString(v.Name) > 100 || v.DailyLimitDays < 0 || v.DailyLimitDays > 365000 || v.AccountLimitDays < 0 || v.AccountLimitDays > 3650 || (v.Active && (v.DailyLimitDays < v.Days || v.AccountLimitDays < v.Days)) || !utf8.ValidString(v.Notification) || utf8.RuneCountInString(v.Notification) > 4096 {
		return ErrBenefitSource
	}
	return r.configure(ctx, command, reason, "benefit_rule", map[string]any{"rule_id": v.ID, "expected_revision": v.ExpectedRevision, "active": v.Active, "name": v.Name, "days": v.Days, "inactivity_days": v.InactivityDays, "daily_limit_days": v.DailyLimitDays, "account_limit_days": v.AccountLimitDays, "notification_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(v.Notification)))}, func(tx *sql.Tx, _ time.Time) error {
		var result sql.Result
		var err error
		if v.ExpectedRevision == 0 {
			result, err = tx.ExecContext(ctx, `INSERT INTO benefit_rules(id,revision,active,inactivity_days,days,notification,name,daily_limit_days,account_limit_days) VALUES($1,1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, v.ID, v.Active, v.InactivityDays, v.Days, v.Notification, v.Name, v.DailyLimitDays, v.AccountLimitDays)
		} else {
			result, err = tx.ExecContext(ctx, `UPDATE benefit_rules SET revision=revision+1,active=$3,inactivity_days=$4,days=$5,notification=$6,name=$7,daily_limit_days=$8,account_limit_days=$9 WHERE id=$1 AND revision=$2`, v.ID, v.ExpectedRevision, v.Active, v.InactivityDays, v.Days, v.Notification, v.Name, v.DailyLimitDays, v.AccountLimitDays)
		}
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return ErrAllocationResolution
		}
		return err
	})
}

// Accept is the canonical implementation of the existing Onboarding.Accept port.
// Marketing never follows from legal consent. One initial-trial row per account
// survives reconsent, disabled trials, process restarts and repeated registration.
func (r *BenefitRuntime) Accept(ctx context.Context, id uuid.UUID, version, source string) error {
	return r.accept(ctx, id, version, source, "")
}

// AcceptForEpoch checks the authenticated epoch under the SAME transaction's
// policy fence as publication/acceptance. An outer fence on another connection
// could deadlock with an exclusive publication queued between the two locks.
func (r *BenefitRuntime) AcceptForEpoch(ctx context.Context, id uuid.UUID, version, source, epoch string) error {
	if !validCatalogID(epoch) {
		return ErrBenefitSource
	}
	return r.accept(ctx, id, version, source, epoch)
}

func (r *BenefitRuntime) accept(ctx context.Context, id uuid.UUID, version, source, epoch string) error {
	if actor.FromContext(ctx).Authorize(actor.Self, id.String()) != nil {
		return actor.ErrForbidden
	}
	if source != "web" && source != "miniapp" && source != "bot" {
		return ErrBenefitSource
	}
	tx, state, _, now, err := r.a.beginWithFence(ctx, id.String(), true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if epoch != "" {
		if err = requireRestoreEpoch(ctx, tx, epoch); err != nil {
			return err
		}
	}
	if state != "enabled" {
		return ErrBenefitIneligible
	}
	c, err := readBenefitConfiguration(ctx, tx)
	configured := err == nil
	if errors.Is(err, sql.ErrNoRows) && r.strictLegal {
		// Published legal consent is independent of the optional benefit/trial
		// configuration. Until the owner initializes that configuration, use the
		// immutable legal head as the consent version and do not create a trial.
		var current string
		if err = tx.QueryRowContext(ctx, `SELECT version FROM legal_current WHERE singleton`).Scan(&current); err != nil {
			return service.ErrDocumentsUnavailable
		}
		if current != version {
			return service.ErrLegalVersionChanged
		}
		c.LegalVersion = current
	} else if err != nil {
		return err
	}
	if c.LegalVersion != version {
		return service.ErrLegalVersionChanged
	}
	if err = requireLegalHead(ctx, tx, version, r.strictLegal); err != nil {
		return service.ErrDocumentsUnavailable
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO benefit_consents(user_id,version,source,accepted_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, version, source, now); err != nil {
		return err
	}
	if !configured {
		// Consent is durable now; there is no configured trial programme to
		// snapshot or queue. Owner initialization always starts with trial off.
		return tx.Commit()
	}
	var paid bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events f JOIN orders o ON o.id=f.order_id WHERE f.user_id=$1 AND f.kind='paid' AND o.kind='ordinary_period')`, id).Scan(&paid); err != nil {
		return err
	}
	policy, err := catalog.NewPolicy(c.Policy)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(policy.Snapshot())
	status := "cancelled"
	if c.TrialEnabled && !paid {
		status = "pending"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO benefit_trials(user_id,consent_version,days,policy_snapshot,state,created_at,next_attempt_at) VALUES($1,$2,$3,$4,$5,$6,$6) ON CONFLICT DO NOTHING`, id, version, c.TrialDays, string(raw), status, now)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (r *BenefitRuntime) SetMarketing(ctx context.Context, id uuid.UUID, enabled bool) error {
	if actor.FromContext(ctx).Authorize(actor.Self, id.String()) != nil {
		return actor.ErrForbidden
	}
	tx, state, _, now, err := r.a.beginWithFence(ctx, id.String(), true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if state != "enabled" {
		return ErrBenefitIneligible
	}
	c, err := readBenefitConfiguration(ctx, tx)
	if err != nil {
		return err
	}
	var accepted bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM benefit_consents WHERE user_id=$1 AND version=$2)`, id, c.LegalVersion).Scan(&accepted); err != nil {
		return err
	}
	if enabled && !accepted {
		return ErrBenefitIneligible
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO benefit_preferences(user_id,marketing,changed_at,marketing_consent_at)
	 VALUES($1,$2,$3::timestamptz,CASE WHEN $2 THEN $3::timestamptz ELSE NULL::timestamptz END)
	 ON CONFLICT(user_id) DO UPDATE SET marketing=excluded.marketing,changed_at=excluded.changed_at,
	 marketing_consent_at=CASE WHEN excluded.marketing THEN COALESCE(benefit_preferences.marketing_consent_at,excluded.changed_at) ELSE NULL END`, id, enabled, now)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *BenefitRuntime) ReadNotificationPreferences(ctx context.Context, id uuid.UUID) (UserNotificationPreferences, error) {
	v := UserNotificationPreferences{Reminders: true, Traffic: true, Support: true, Timezone: "UTC", QuietStart: 22, QuietEnd: 8}
	err := r.a.db.QueryRowContext(ctx, `SELECT reminders,traffic,support,marketing,timezone,quiet_hours,quiet_start,quiet_end FROM benefit_preferences WHERE user_id=$1`, id).Scan(&v.Reminders, &v.Traffic, &v.Support, &v.Marketing, &v.Timezone, &v.QuietHours, &v.QuietStart, &v.QuietEnd)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	return v, err
}

func (r *BenefitRuntime) MarkOnboardingComplete(ctx context.Context, id uuid.UUID) error {
	if actor.FromContext(ctx).Authorize(actor.Self, id.String()) != nil {
		return actor.ErrForbidden
	}
	tx, state, _, _, err := r.a.beginWithFence(ctx, id.String(), true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if state != "enabled" {
		return ErrBenefitIneligible
	}
	_, err = tx.ExecContext(ctx, `UPDATE users SET onboarding_completed=true,revision=revision+1 WHERE id=$1 AND NOT onboarding_completed`, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *BenefitRuntime) UpdateNotificationPreferences(ctx context.Context, id uuid.UUID, v UserNotificationPreferences) error {
	if actor.FromContext(ctx).Authorize(actor.Self, id.String()) != nil {
		return actor.ErrForbidden
	}
	if len(v.Timezone) > 100 || v.QuietStart < 0 || v.QuietStart > 23 || v.QuietEnd < 0 || v.QuietEnd > 23 || (v.QuietHours && v.QuietStart == v.QuietEnd) {
		return ErrBenefitSource
	}
	if _, err := time.LoadLocation(v.Timezone); err != nil {
		return ErrBenefitSource
	}
	tx, state, _, now, err := r.a.beginWithFence(ctx, id.String(), true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if state != "enabled" {
		return ErrBenefitIneligible
	}
	if v.Marketing {
		c, e := readBenefitConfiguration(ctx, tx)
		if errors.Is(e, sql.ErrNoRows) {
			return ErrBenefitIneligible
		}
		if e != nil {
			return e
		}
		var accepted bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM benefit_consents WHERE user_id=$1 AND version=$2)`, id, c.LegalVersion).Scan(&accepted); e != nil {
			return e
		}
		if !accepted {
			return ErrBenefitIneligible
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO benefit_preferences(user_id,marketing,changed_at,reminders,traffic,support,timezone,quiet_hours,quiet_start,quiet_end,marketing_consent_at)
	 VALUES($1,$2,$3::timestamptz,$4,$5,$6,$7,$8,$9,$10,CASE WHEN $2 THEN $3::timestamptz ELSE NULL::timestamptz END)
	 ON CONFLICT(user_id) DO UPDATE SET marketing=excluded.marketing,changed_at=excluded.changed_at,
	 reminders=excluded.reminders,traffic=excluded.traffic,support=excluded.support,timezone=excluded.timezone,
	 quiet_hours=excluded.quiet_hours,quiet_start=excluded.quiet_start,quiet_end=excluded.quiet_end,
	 marketing_consent_at=CASE WHEN excluded.marketing THEN COALESCE(benefit_preferences.marketing_consent_at,excluded.changed_at) ELSE NULL END`, id, v.Marketing, now, v.Reminders, v.Traffic, v.Support, v.Timezone, v.QuietHours, v.QuietStart, v.QuietEnd)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (r *BenefitRuntime) principal(p actor.Principal, owner string, trial bool) bool {
	return (trial && p.Authorize(actor.Self, owner) == nil) || (p.Kind == actor.Worker && p.Channel == actor.Job && p.ID == r.workerID && p.AccountID == owner)
}
func (r *BenefitRuntime) eligible(ctx context.Context, tx *sql.Tx, owner string, marketing bool) (BenefitConfiguration, error) {
	c, err := readBenefitConfiguration(ctx, tx)
	if err != nil {
		return c, err
	}
	if err = requireLegalHead(ctx, tx, c.LegalVersion, r.strictLegal); err != nil {
		return c, service.ErrDocumentsUnavailable
	}
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM benefit_consents c JOIN users u ON u.id=c.user_id WHERE c.user_id=$1 AND c.version=$2 AND u.access_state='enabled') AND (NOT $3 OR EXISTS(SELECT 1 FROM benefit_preferences WHERE user_id=$1 AND marketing))`, owner, c.LegalVersion, marketing).Scan(&ready)
	if err == nil && !ready {
		err = ErrBenefitIneligible
	}
	return c, err
}
func (r *BenefitRuntime) AuthorizeBenefit(ctx context.Context, tx *sql.Tx, p actor.Principal, q BenefitRequest, old *PeriodTerms) (ApprovedBenefit, error) {
	var out ApprovedBenefit
	if !r.principal(p, q.OwnerID, q.Kind == "trial") {
		return out, actor.ErrForbidden
	}
	c, err := r.eligible(ctx, tx, q.OwnerID, q.Kind == "automation")
	if err != nil {
		return out, err
	}
	if old != nil {
		out = ApprovedBenefit{old.Policy.Snapshot(), old.Period.Days}
	} else if q.Kind == "trial" {
		var status string
		var raw []byte
		err = tx.QueryRowContext(ctx, `SELECT state,days,policy_snapshot FROM benefit_trials WHERE user_id=$1 FOR UPDATE`, q.OwnerID).Scan(&status, &out.Days, &raw)
		if err != nil {
			return out, err
		}
		if !c.TrialEnabled || status != "pending" {
			return out, ErrBenefitIneligible
		}
		var paid bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM financial_events f JOIN orders o ON o.id=f.order_id WHERE f.user_id=$1 AND f.kind='paid' AND o.kind='ordinary_period')`, q.OwnerID).Scan(&paid); err != nil {
			return out, err
		}
		if paid {
			return out, errTrialSuperseded
		}
		if err = json.Unmarshal(raw, &out.Policy); err != nil {
			return out, err
		}
	} else if q.Kind == "automation" {
		var active, pending bool
		err = tx.QueryRowContext(ctx, `SELECT r.active,r.days,EXISTS(SELECT 1 FROM benefit_automation_pending p WHERE p.rule_id=r.id AND p.user_id=$2) FROM benefit_rules r WHERE r.id=$1 FOR SHARE`, q.RuleID, q.OwnerID).Scan(&active, &out.Days, &pending)
		if err != nil {
			return out, err
		}
		if !active || !pending || out.Days != q.RequestedDays {
			return out, ErrBenefitIneligible
		}
		out.Policy = c.Policy
	} else {
		return out, ErrBenefitSource
	}
	if err = r.authority.AuthorizeBenefitBudget(ctx, tx, p, q, out.Policy, out.Days, old != nil); err != nil {
		return out, err
	}
	if r.strictLegal && q.Kind == "trial" {
		if err = r.reserveTrialBudget(ctx, tx, q, out, old); err != nil {
			return out, err
		}
	}
	return out, nil
}
func (r *BenefitRuntime) CompleteBenefit(ctx context.Context, tx *sql.Tx, q BenefitRequest, right PeriodTerms, now time.Time) error {
	if q.Kind == "trial" {
		result, err := tx.ExecContext(ctx, `UPDATE benefit_trials SET state='granted',period_id=$2 WHERE user_id=$1 AND (state='pending' OR (state='granted' AND period_id=$2))`, q.OwnerID, right.ID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return ErrBenefitIneligible
		}
		return err
	}
	inserted, err := tx.ExecContext(ctx, `INSERT INTO benefit_executions(user_id,rule_id,period_id,executed_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, q.OwnerID, q.RuleID, right.ID, now)
	if err != nil {
		return err
	}
	var period string
	if err = tx.QueryRowContext(ctx, `SELECT period_id FROM benefit_executions WHERE user_id=$1 AND rule_id=$2`, q.OwnerID, q.RuleID).Scan(&period); err != nil {
		return err
	}
	if period != right.ID {
		return ErrBenefitSource
	}
	count, err := inserted.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO benefit_notifications(user_id,rule_id,body,created_at) SELECT $1,id,notification,$3 FROM benefit_rules WHERE id=$2 AND notification<>'' ON CONFLICT DO NOTHING`, q.OwnerID, q.RuleID, now)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM benefit_automation_pending WHERE user_id=$1 AND rule_id=$2`, q.OwnerID, q.RuleID)
	return err
}

// QueueAutomation preserves the existing inactivity_days semantics: expired
// canonical access (not last_seen_at), or an already durable pending execution.
func (r *BenefitRuntime) QueueAutomation(ctx context.Context, owner string, rule int64) error {
	tx, state, _, now, err := r.a.beginWithFence(ctx, owner, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if state != "enabled" {
		return ErrBenefitIneligible
	}
	if _, err = r.eligible(ctx, tx, owner, true); err != nil {
		return err
	}
	var ready bool
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(active AND NOT EXISTS(SELECT 1 FROM benefit_executions e WHERE e.user_id=$2 AND e.rule_id=r.id) AND (EXISTS(SELECT 1 FROM benefit_automation_pending p WHERE p.user_id=$2 AND p.rule_id=r.id) OR (SELECT max(ends_at) FROM access_periods WHERE user_id=$2 AND state<>'cancelled') < $3::timestamptz - inactivity_days*INTERVAL '1 day'),false) FROM benefit_rules r WHERE id=$1 FOR SHARE`, rule, owner, now).Scan(&ready)
	if err != nil {
		return err
	}
	if !ready {
		return ErrBenefitIneligible
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO benefit_automation_pending(user_id,rule_id,created_at,next_attempt_at) VALUES($1,$2,$3,$3) ON CONFLICT DO NOTHING`, owner, rule, now)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (r *BenefitRuntime) ProcessAutomations(ctx context.Context) error { return r.Run(ctx, 50) }

// Run is bounded startup/restart catch-up. No remote request, bot, legacy writer,
// Redis lease or compiler is invoked. Every candidate is rechecked under owner lock.
func (r *BenefitRuntime) Run(ctx context.Context, limit int) error {
	if limit <= 0 || limit > 100 {
		return ErrBenefitSource
	}
	clockTx, err := r.a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	at, err := r.a.transactionTime(ctx, clockTx)
	if err != nil {
		clockTx.Rollback()
		return err
	}
	if err = clockTx.Commit(); err != nil {
		return err
	}
	// Selection only: actual eligibility/clock are checked in QueueAutomation.
	rows, err := r.a.db.QueryContext(ctx, `SELECT u.id,r.id FROM users u CROSS JOIN benefit_rules r JOIN benefit_configuration c ON c.singleton WHERE u.access_state='enabled' AND r.active AND EXISTS(SELECT 1 FROM benefit_consents WHERE user_id=u.id AND version=c.legal_version) AND EXISTS(SELECT 1 FROM benefit_preferences WHERE user_id=u.id AND marketing) AND NOT EXISTS(SELECT 1 FROM benefit_executions WHERE user_id=u.id AND rule_id=r.id) AND NOT EXISTS(SELECT 1 FROM benefit_automation_pending WHERE user_id=u.id AND rule_id=r.id) AND (SELECT max(ends_at) FROM access_periods WHERE user_id=u.id AND state<>'cancelled') < $1::timestamptz - r.inactivity_days*INTERVAL '1 day' ORDER BY u.id,r.id LIMIT $2`, at.UTC(), limit)
	if err != nil {
		return err
	}
	type job struct {
		owner      string
		rule, days int64
	}
	var queue []job
	for rows.Next() {
		var j job
		if err = rows.Scan(&j.owner, &j.rule); err != nil {
			break
		}
		queue = append(queue, j)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	for _, j := range queue {
		if e := r.QueueAutomation(ctx, j.owner, j.rule); e != nil && !errors.Is(e, ErrBenefitIneligible) {
			return e
		}
	}
	rows, err = r.a.db.QueryContext(ctx, `SELECT * FROM (SELECT t.user_id::text owner,0::bigint rule,t.days,0 priority FROM benefit_trials t JOIN users u ON u.id=t.user_id JOIN benefit_configuration c ON c.singleton WHERE t.state='pending' AND c.trial_enabled AND u.access_state='enabled' AND t.next_attempt_at<=$1 AND EXISTS(SELECT 1 FROM benefit_consents WHERE user_id=t.user_id AND version=c.legal_version) UNION ALL SELECT p.user_id::text,p.rule_id,r.days,1 FROM benefit_automation_pending p JOIN benefit_rules r ON r.id=p.rule_id JOIN users u ON u.id=p.user_id JOIN benefit_configuration c ON c.singleton WHERE r.active AND u.access_state='enabled' AND p.next_attempt_at<=$1 AND EXISTS(SELECT 1 FROM benefit_consents WHERE user_id=p.user_id AND version=c.legal_version) AND EXISTS(SELECT 1 FROM benefit_preferences WHERE user_id=p.user_id AND marketing)) due ORDER BY priority,owner,rule LIMIT $2`, at.UTC(), limit)
	if err != nil {
		return err
	}
	queue = nil
	for rows.Next() {
		var j job
		var priority int
		if err = rows.Scan(&j.owner, &j.rule, &j.days, &priority); err != nil {
			break
		}
		queue = append(queue, j)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	var failures []error
	for _, j := range queue {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		worker := actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: r.workerID, AccountID: j.owner})
		if j.rule == 0 {
			err = r.grants.GrantInitialBenefit(worker, uuid.MustParse(j.owner))
		} else {
			err = r.grants.GrantBenefit(worker, uuid.MustParse(j.owner), "automation:"+strconv.FormatInt(j.rule, 10), "automation_rule", int(j.days))
		}
		if err == nil {
			continue
		}
		superseded := j.rule == 0 && errors.Is(err, errTrialSuperseded)
		if !superseded {
			failures = append(failures, fmt.Errorf("benefit pending: %w", err))
		}
		tx, _, _, now, e := r.a.beginWithFence(ctx, j.owner, true)
		if e != nil {
			return e
		}
		if superseded {
			_, e = tx.ExecContext(ctx, `UPDATE benefit_trials SET state='cancelled' WHERE user_id=$1 AND state='pending' AND EXISTS(SELECT 1 FROM financial_events f JOIN orders o ON o.id=f.order_id WHERE f.user_id=$1 AND f.kind='paid' AND o.kind='ordinary_period')`, j.owner)
		} else if j.rule == 0 {
			_, e = tx.ExecContext(ctx, `UPDATE benefit_trials SET attempts=attempts+1,next_attempt_at=$2 WHERE user_id=$1 AND state='pending'`, j.owner, now.Add(r.retry))
		} else {
			_, e = tx.ExecContext(ctx, `UPDATE benefit_automation_pending SET attempts=attempts+1,next_attempt_at=$3 WHERE user_id=$1 AND rule_id=$2`, j.owner, j.rule, now.Add(r.retry))
		}
		if e == nil {
			e = tx.Commit()
		} else {
			tx.Rollback()
		}
		if e != nil {
			return e
		}
	}
	return errors.Join(failures...)
}

func (r *BenefitRuntime) OwnsQueue(q *VPNQueue) bool            { return q != nil && q.periods == r.a }
func (r *BenefitRuntime) OwnsAllocator(a *PeriodAllocator) bool { return r.a == a }

// Used by composed source adapters while their own policy/account transaction
// is already held. This is not a replacement for actor/scope/budget authority.
func (r *BenefitRuntime) AuthorizeConsent(ctx context.Context, tx *sql.Tx, owner string) error {
	_, err := r.eligible(ctx, tx, owner, false)
	return err
}

// AuthorizeCurrentBenefitConsent verifies the recoverable published legal head
// and the recipient's consent inside the caller's policy/account transaction.
// It grants no actor, source or budget authority.
func AuthorizeCurrentBenefitConsent(ctx context.Context, tx *sql.Tx, owner string) error {
	if tx == nil {
		return actor.ErrForbidden
	}
	r := BenefitRuntime{strictLegal: true}
	return r.AuthorizeConsent(ctx, tx, owner)
}
