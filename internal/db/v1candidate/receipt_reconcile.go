package v1candidate

import (
	"context"
	"database/sql"

	"remnawave-fusion/internal/payment"
)

const receiptForAttempt = `SELECT i.id FROM payment_inbox i WHERE i.provider=$1 AND i.merchant=$2 AND i.origin='webhook' AND i.state IN ('received','awaiting_time') AND (i.external_tx=$3 OR i.binding->>'attempt_id'=$4) ORDER BY i.received_at,i.id LIMIT 1`
const receiptDue = `EXISTS(SELECT 1 FROM payment_inbox i WHERE i.provider=payment_attempts.provider AND i.merchant=payment_attempts.merchant AND i.origin='webhook' AND i.state IN ('received','awaiting_time') AND (i.external_tx=payment_attempts.external_tx OR i.binding->>'attempt_id'=payment_attempts.id::text))`

// Receipts share the existing leader, retry schedule, concurrency and RPS budget.
// A callback may recover an unknown create's transaction through our signed
// reference, but only ProcessInbox's private GET can create a money fact.
func (s *PaymentReconciler) WithReceipts(m *MoneyStore, p *payment.ExactPlatega, timing PaidTimeResolver) (*PaymentReconciler, error) {
	if s == nil || m == nil || p == nil || m.journal != s.journal {
		return nil, ErrAttemptScope
	}
	name, merchant := p.Scope()
	if name != s.provider || merchant != s.merchant {
		return nil, ErrAttemptScope
	}
	copy := *s
	copy.receipts = true
	copy.poll = func(ctx context.Context, a AttemptRecord) error {
		var id string
		err := m.journal.drafts.db.QueryRowContext(ctx, receiptForAttempt, s.provider, s.merchant, a.ExternalTx, a.ID).Scan(&id)
		if err == nil {
			_, err = m.ProcessInbox(ctx, id, p, timing)
			return err
		}
		if err != sql.ErrNoRows {
			return err
		}
		if a.ExternalTx != "" && (a.State == "creating" || a.State == "unknown" || a.State == "pending") {
			return s.poll(ctx, a)
		}
		return nil
	}
	return &copy, nil
}
