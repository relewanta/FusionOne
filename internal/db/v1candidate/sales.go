package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

var ErrSalesPaused = errors.New("sales_paused")
var ErrSalesRevision = errors.New("sales_policy_revision_conflict")

// Authority is a trusted local membership/session and safety verifier, not a
// client DTO. Implementations must use this transaction and do no remote I/O.
// No candidate-to-legacy RBAC binding or external readiness is implied here.
type SalesAuthority interface {
	AuthorizeSales(context.Context, *sql.Tx, actor.Principal, time.Time) error
	VerifySalesResume(context.Context, *sql.Tx, string, time.Time) error
}

// ConsumeTestInvoice records the one-ruble test dispatch before the network
// call. It requires the normal sales fence and the same frozen attempt; replay
// remains denied even after a process restart or an ambiguous provider response.
func (j *AttemptJournal) ConsumeTestInvoice(ctx context.Context, c AttemptCommand, e payment.ExactContext) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		if c.Provider != "platega" || a.State != "creating" || e.AmountMinor != 100 || exactAttemptContext(a) != e {
			return ErrAttemptScope
		}
		q := a.Prepared.UnverifiedServerContext()
		global, kind, err := requireSalesOpen(ctx, tx, q.Kind)
		if err != nil {
			return err
		}
		now := j.drafts.now().UTC().Truncate(time.Microsecond)
		if !now.Before(e.ValidUntil) {
			return orderdraft.ErrExpired
		}
		admission := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:sales-admission:"+a.ID)).String()
		var raw []byte
		if err := tx.QueryRowContext(ctx, `SELECT safe_diff FROM admin_audit WHERE id=$1 AND action='sales_create_admitted'`, admission).Scan(&raw); err != nil {
			return ErrAttemptResolution
		}
		var v SalesAdmission
		if json.Unmarshal(raw, &v) != nil || v.AttemptID != a.ID || v.OrderID != a.OrderID || v.OwnerID != a.OwnerID || v.GlobalRevision != global || v.KindRevision != kind || !now.Before(v.Deadline) {
			return ErrAttemptResolution
		}
		// The durable fence is per exact frozen attempt. A new attempt is
		// admitted only through the explicit owner-authorized TEST replacement
		// flow, which rechecks the previous transaction as CANCELED before sales
		// admission; replay of this attempt still collides after restart.
		id := testInvoiceDispatchAuditID(c.Merchant, c.ID)
		diff, _ := json.Marshal(map[string]string{"attempt_id": c.ID, "order_id": c.OrderID, "owner_id": c.OwnerID})
		res, err := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'checkout','owner_authorized_one_ruble_test','test_invoice_dispatch',$2,$3) ON CONFLICT(id) DO NOTHING`, id, string(diff), now)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n != 1 {
			return ErrAttemptResolution
		}
		return nil
	})
}

func testInvoiceDispatchAuditID(merchant, attempt string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:one-ruble-test:"+merchant+":"+attempt)).String()
}

type SalesStore struct {
	db        *sql.DB
	now       func() time.Time
	authority SalesAuthority
}

var ErrSalesConfiguration = errors.New("sales_configuration_unavailable")
var ErrSalesMerchant = errors.New("sales_merchant_unverified")

type SalesChange struct {
	ID, Scope, Mode, Reason string
	ExpectedRevision        int64
}
type SalesPolicy struct {
	Scope, Mode, Actor, Reason string
	Revision                   int64
	ChangedAt                  time.Time
}
type SalesAdmission struct {
	LegalVersion                      string `json:"legal_version,omitempty"`
	AttemptID, OrderID, OwnerID, Kind string
	GlobalRevision, KindRevision      int64
	AdmittedAt, Deadline              time.Time
}

func NewSalesStore(db *sql.DB, now func() time.Time, authority SalesAuthority) (*SalesStore, error) {
	if db == nil || now == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &SalesStore{db, now, authority}, nil
}
func salesScope(scope string) bool {
	return scope == "all" || scope == "ordinary_period" || scope == "device_extension" || scope == "bypass_pack"
}
func salesWriteLock(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`)
	return err
}
func salesKnownRecovery(ctx context.Context, tx *sql.Tx) error {
	var hold bool
	if err := tx.QueryRowContext(ctx, `SELECT recovery_hold FROM security_recovery_state WHERE singleton FOR SHARE`).Scan(&hold); err != nil {
		if err == sql.ErrNoRows {
			return ErrSalesPaused
		}
		return err
	}
	if hold {
		return ErrSalesPaused
	}
	return nil
}
func requireSalesOpen(ctx context.Context, tx *sql.Tx, kind string) (int64, int64, error) {
	if !salesScope(kind) || kind == "all" {
		return 0, 0, ErrSalesPaused
	}
	if err := salesKnownRecovery(ctx, tx); err != nil {
		return 0, 0, err
	}
	var global, specific int64
	var gm, km string
	err := tx.QueryRowContext(ctx, `SELECT g.revision,g.mode,k.revision,k.mode FROM sales_policy g CROSS JOIN sales_policy k WHERE g.scope='all' AND k.scope=$1`, kind).Scan(&global, &gm, &specific, &km)
	if err == sql.ErrNoRows {
		return 0, 0, ErrSalesPaused
	}
	if err != nil {
		return 0, 0, err
	}
	if gm != "open" || km != "open" {
		return 0, 0, ErrSalesPaused
	}
	return global, specific, nil
}

// CanOpen reports whether the canonical R1 policy currently admits purchase
// creation for kind. It shares the same gate used by writes and exposes no
// policy details to callers.
func (s *SalesStore) CanOpen(ctx context.Context, kind string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	_, _, err = requireSalesOpen(ctx, tx, kind)
	if errors.Is(err, ErrSalesPaused) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Prepare inserts closed defaults, never overwrites a persisted owner's mode.
func (s *SalesStore) Prepare(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = salesWriteLock(ctx, tx); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sales_policy(scope,mode,revision,actor,reason,changed_at) SELECT scope,'paused',1,'system','initial_closed',$1 FROM unnest(ARRAY['all','ordinary_period','device_extension','bypass_pack']) scope ON CONFLICT(scope) DO NOTHING`, s.now().UTC())
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *SalesStore) authorize(ctx context.Context, tx *sql.Tx, now time.Time) (actor.Principal, error) {
	p := actor.FromContext(ctx)
	if p.Authorize(actor.Owner, "") != nil || s.authority == nil {
		return p, actor.ErrForbidden
	}
	if err := s.authority.AuthorizeSales(ctx, tx, p, now); err != nil {
		return p, actor.ErrForbidden
	}
	return p, nil
}
func (s *SalesStore) Change(ctx context.Context, c SalesChange) (SalesPolicy, error) {
	var out SalesPolicy
	if !validCatalogID(c.ID) || !salesScope(c.Scope) || (c.Mode != "open" && c.Mode != "paused") || !safeEvidenceRef.MatchString(c.Reason) || c.ExpectedRevision < 1 {
		return out, orderdraft.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = salesWriteLock(ctx, tx); err != nil {
		return out, err
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	p, err := s.authorize(ctx, tx, now)
	if err != nil {
		return out, err
	}
	// Command replay is exact and still requires current authorization.
	var raw []byte
	var auditActor, auditReason string
	err = tx.QueryRowContext(ctx, `SELECT safe_diff,actor,reason FROM admin_audit WHERE id=$1 AND action='sales_policy_changed'`, c.ID).Scan(&raw, &auditActor, &auditReason)
	if err == nil {
		var old struct {
			Command SalesChange
			Policy  SalesPolicy
		}
		if json.Unmarshal(raw, &old) != nil || old.Command != c || auditActor != p.ID || auditReason != c.Reason {
			return out, ErrSalesRevision
		}
		return old.Policy, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return out, err
	}
	if c.Mode == "open" {
		if err = salesKnownRecovery(ctx, tx); err != nil {
			return out, err
		}
		if err = s.authority.VerifySalesResume(ctx, tx, c.Scope, now); err != nil {
			return out, err
		}
	}
	err = tx.QueryRowContext(ctx, `UPDATE sales_policy SET mode=$2,revision=revision+1,actor=$3,reason=$4,changed_at=$5 WHERE scope=$1 AND revision=$6 RETURNING scope,mode,revision,actor,reason,changed_at`, c.Scope, c.Mode, p.ID, c.Reason, now, c.ExpectedRevision).Scan(&out.Scope, &out.Mode, &out.Revision, &out.Actor, &out.Reason, &out.ChangedAt)
	if err == sql.ErrNoRows {
		return out, ErrSalesRevision
	}
	if err != nil {
		return out, err
	}
	// The global control changes every admission scope in the same transaction.
	// Keep individual scopes readable for older clients and existing records.
	if c.Scope == "all" {
		if _, err = tx.ExecContext(ctx, `UPDATE sales_policy SET mode=$1,revision=revision+1,actor=$2,reason=$3,changed_at=$4 WHERE scope IN ('ordinary_period','device_extension','bypass_pack')`, c.Mode, p.ID, c.Reason, now); err != nil {
			return out, err
		}
	}
	raw, _ = json.Marshal(struct {
		Command SalesChange
		Policy  SalesPolicy
	}{c, out})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,$3,'sales_policy_changed',$4,$5)`, c.ID, p.ID, c.Reason, string(raw), now)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// EnterRecovery is an explicit trusted DR/bootstrap operation: it forces closed
// policies regardless of their snapshot values. It does not clear recovery hold.
func (s *SalesStore) EnterRecovery(ctx context.Context, epoch string) error {
	if !validCatalogID(epoch) {
		return orderdraft.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = salesWriteLock(ctx, tx); err != nil {
		return err
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	_, err = tx.ExecContext(ctx, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,true,1) ON CONFLICT(singleton) DO UPDATE SET restore_epoch=EXCLUDED.restore_epoch,recovery_hold=true,restore_completed_at=NULL,revision=security_recovery_state.revision+1`, epoch)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sales_policy(scope,mode,revision,actor,reason,changed_at) SELECT scope,'recovery_hold',1,'system','restore_closed',$1 FROM unnest(ARRAY['all','ordinary_period','device_extension','bypass_pack']) scope ON CONFLICT(scope) DO UPDATE SET mode='recovery_hold',revision=sales_policy.revision+1,actor='system',reason='restore_closed',changed_at=EXCLUDED.changed_at`, now)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]string{"restore_epoch": epoch})
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'system','restore_closed','sales_recovery_hold',$2,$3)`, uuid.NewString(), string(raw), now)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// InFlight lists bounded dispatches which may still become invoices/paid. No
// private payment URL, recovery capsule or provider credentials leave this API.
func (s *SalesStore) InFlight(ctx context.Context, limit int) ([]SalesAdmission, error) {
	return s.inFlight(ctx, "", limit)
}

func (s *SalesStore) inFlight(ctx context.Context, owner string, limit int) ([]SalesAdmission, error) {
	if limit < 1 || limit > 100 {
		return nil, orderdraft.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = s.authorize(ctx, tx, s.now().UTC()); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.safe_diff FROM admin_audit a JOIN payment_attempts p ON p.id::text=a.safe_diff->>'AttemptID' WHERE a.action='sales_create_admitted' AND p.state IN ('creating','unknown') AND ($2='' OR p.user_id::text=$2) ORDER BY a.occurred_at,a.id LIMIT $1`, limit, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SalesAdmission{}
	for rows.Next() {
		var raw []byte
		var v SalesAdmission
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// The journal's shared policy fence spans applicability, policy revisions and
// the immutable dispatch receipt. Stop takes the exclusive SAME fence.
func (j *AttemptJournal) admitCreate(ctx context.Context, c AttemptCommand) error {
	return j.locked(ctx, c, func(tx *sql.Tx, a AttemptRecord) error {
		version, err := j.drafts.consentVersion(ctx, tx, c.OwnerID)
		if err != nil {
			return err
		}
		if err := j.applicabilityLocked(ctx, tx, c, a, true); err != nil {
			return err
		}
		q := a.Prepared.UnverifiedServerContext()
		global, kind, err := requireSalesOpen(ctx, tx, q.Kind)
		if err != nil {
			return err
		}
		now := j.drafts.now().UTC().Truncate(time.Microsecond)
		v := SalesAdmission{version, a.ID, a.OrderID, a.OwnerID, q.Kind, global, kind, now, now.Add(10 * time.Second)}
		raw, _ := json.Marshal(v)
		id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:sales-admission:"+a.ID)).String()
		result, err := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'checkout','bounded_create','sales_create_admitted',$2,$3) ON CONFLICT(id) DO NOTHING`, id, string(raw), now)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrAttemptResolution
		}
		return nil
	})
}
