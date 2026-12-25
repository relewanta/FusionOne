package v1candidate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"remnawave-fusion/internal/payment"
	"sync"
	"time"
)

var ErrPaymentReconcileBusy = errors.New("payment_reconciliation_busy")

type PaymentReconcilePolicy struct {
	Batch, Concurrency, RPS                            int
	RunBudget, RequestTimeout, Interval, MaxAge, Grace time.Duration
}
type PaymentReconcileReport struct {
	Claimed, Polled, Failed int
	Elapsed                 time.Duration
}
type PaymentReconcileMetrics struct {
	Pending, UnknownWithoutID, OverAge int64
	OldestAge                          time.Duration
}
type PaymentPoll func(context.Context, AttemptRecord) error
type PaymentReconciler struct {
	journal            *AttemptJournal
	provider, merchant string
	policy             PaymentReconcilePolicy
	poll               PaymentPoll
	receipts           bool
	clock              func(context.Context, *sql.Tx) (time.Time, error)
}

func NewPaymentReconciler(j *AttemptJournal, provider, merchant string, p PaymentReconcilePolicy, poll PaymentPoll) (*PaymentReconciler, error) {
	if j == nil || provider == "" || merchant == "" || len(provider) > 128 || len(merchant) > 128 || poll == nil || p.Batch < 1 || p.Batch > 1000 || p.Concurrency < 1 || p.Concurrency > 4 || p.RPS < 1 || p.RPS > 1000 || p.RunBudget <= 0 || p.RequestTimeout <= 0 || p.RequestTimeout > p.RunBudget || p.Interval < p.RequestTimeout || p.Interval%time.Microsecond != 0 || p.MaxAge <= 0 || p.Grace < 0 || p.MaxAge > 365*24*time.Hour || p.Grace > 365*24*time.Hour {
		return nil, ErrAttemptScope
	}
	s := &PaymentReconciler{journal: j, provider: provider, merchant: merchant, policy: p, poll: poll}
	s.clock = func(ctx context.Context, tx *sql.Tx) (time.Time, error) {
		var now time.Time
		err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now)
		return now.UTC().Truncate(time.Microsecond), err
	}
	return s, nil
}

// Existing exact lookup and immutable money writer, no invoice Create and no
// account/quote-TTL applicability gate for an already accepted payment.
func VerifiedPaymentPoll(m *MoneyStore, provider CheckoutTransport, timing PaidTimeResolver) (PaymentPoll, error) {
	if m == nil || provider == nil {
		return nil, ErrAttemptScope
	}
	return func(ctx context.Context, a AttemptRecord) error {
		scope, merchant := provider.Scope()
		if a.Provider != scope || a.Merchant != merchant || a.ExternalTx == "" {
			return ErrAttemptScope
		}
		var verified payment.ExactStatus
		if a.SupersededAt.Valid && a.State == "pending" {
			if canceler, ok := provider.(interface {
				CancelUnpaid(context.Context, payment.ExactContext, string) (payment.ExactStatus, error)
			}); ok {
				// Use only authenticated status. If cancellation failed or raced payment,
				// a normal lookup still records the outcome and the worker can retry.
				verified, _ = canceler.CancelUnpaid(ctx, exactAttemptContext(a), a.ExternalTx)
			}
		}
		var err error
		if verified.State() == "unverified" {
			verified, err = provider.Lookup(ctx, exactAttemptContext(a), a.ExternalTx)
		}
		if err != nil {
			return err
		}
		expected, actualMerchant, transaction, err := verified.Values()
		if err != nil || expected != exactAttemptContext(a) || actualMerchant != a.Merchant || transaction != a.ExternalTx {
			return ErrAttemptScope
		}
		var paidTime ServerPaidTime
		if verified.State() == "CONFIRMED" && timing != nil {
			paidTime, err = timing(ctx, verified)
			if err != nil {
				paidTime = ServerPaidTime{}
			}
		}
		_, err = m.RecordVerified(ctx, verified, paidTime)
		return err
	}, nil
}
func (s *PaymentReconciler) claim(ctx context.Context) ([]AttemptRecord, error) {
	tx, err := s.journal.drafts.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now, err := s.clock(ctx, tx)
	if err != nil {
		return nil, err
	}
	eligible := `(state IN ('creating','unknown','pending') AND external_tx IS NOT NULL) OR
		(state='terminal' AND provider_status='provider_canceled' AND external_tx IS NOT NULL AND NOT EXISTS
		(SELECT 1 FROM financial_events f WHERE f.attempt_id=payment_attempts.id AND f.kind='paid'))`
	if s.receipts {
		eligible = "(" + eligible + ") OR " + receiptDue
	}
	rows, err := tx.QueryContext(ctx, attemptSelect+` WHERE provider=$1 AND merchant=$2 AND (`+eligible+`) AND reconcile_after<=$3 ORDER BY reconcile_after,created_at,id LIMIT $4 FOR UPDATE SKIP LOCKED`, s.provider, s.merchant, now, s.policy.Batch)
	if err != nil {
		return nil, err
	}
	out := []AttemptRecord{}
	for rows.Next() {
		a, e := scanAttempt(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, a := range out {
		if _, err = tx.ExecContext(ctx, `UPDATE payment_attempts SET reconcile_after=$2 WHERE id=$1`, a.ID, now.Add(s.policy.Interval)); err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

// One scoped session leader enforces the configured aggregate dispatch cadence
// across processes. Only this dedicated connection holds an advisory lock;
// network calls hold NO row locks/SQL transaction and cannot block callbacks.
func (s *PaymentReconciler) Run(ctx context.Context) (report PaymentReconcileReport, err error) {
	started := time.Now()
	defer func() { report.Elapsed = time.Since(started) }()
	ctx, cancel := context.WithTimeout(ctx, s.policy.RunBudget)
	defer cancel()
	conn, err := s.journal.drafts.db.Conn(ctx)
	if err != nil {
		return report, err
	}
	defer conn.Close()
	key := "fusion:payment-poll:" + s.provider + ":" + s.merchant
	var acquired bool
	if err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, key).Scan(&acquired); err != nil {
		// Cancellation can lose the result AFTER the server acquired the lock.
		// Discard the physical connection rather than return an uncertain lock
		// to the shared SQL pool.
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		return report, err
	}
	if !acquired {
		return report, ErrPaymentReconcileBusy
	}
	defer func() {
		unlock, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer stop()
		var released bool
		if e := conn.QueryRowContext(unlock, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, key).Scan(&released); e != nil || !released {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			if err == nil {
				err = ErrPaymentReconcileBusy
			}
		}
	}()
	ticker := time.NewTicker(time.Second / time.Duration(s.policy.RPS))
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		batch, e := s.claim(ctx)
		if e != nil {
			return report, e
		}
		if len(batch) == 0 {
			return report, nil
		}
		report.Claimed += len(batch)
		jobs := make(chan AttemptRecord)
		outcomes := make(chan error, len(batch))
		var wg sync.WaitGroup
		for range s.policy.Concurrency {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for a := range jobs {
					call, stop := context.WithTimeout(ctx, s.policy.RequestTimeout)
					e := s.poll(call, a)
					stop()
					outcomes <- e
				}
			}()
		}
	dispatch:
		for _, a := range batch {
			select {
			case <-ctx.Done():
				break dispatch
			case <-ticker.C:
			}
			select {
			case <-ctx.Done():
				break dispatch
			case jobs <- a:
			}
		}
		close(jobs)
		wg.Wait()
		close(outcomes)
		for e := range outcomes {
			report.Polled++
			if e != nil {
				report.Failed++
			}
		}
	}
}
func (s *PaymentReconciler) Metrics(ctx context.Context) (PaymentReconcileMetrics, error) {
	var out PaymentReconcileMetrics
	tx, err := s.journal.drafts.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	now, err := s.clock(ctx, tx)
	if err != nil {
		return out, err
	}
	var oldest sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE external_tx IS NULL),count(*) FILTER(WHERE created_at<$3),min(created_at) FROM payment_attempts WHERE provider=$1 AND merchant=$2 AND state IN ('creating','unknown','pending')`, s.provider, s.merchant, now.Add(-s.policy.MaxAge-s.policy.Grace)).Scan(&out.Pending, &out.UnknownWithoutID, &out.OverAge, &oldest)
	if err != nil {
		return out, err
	}
	if oldest.Valid && oldest.Time.Before(now) {
		out.OldestAge = now.Sub(oldest.Time)
	}
	return out, tx.Commit()
}
