package repository

import "context"

// No client dates/IDs or financial tables are accepted by this operation.
func (r *Repository) ExpireDiagnosticAudit(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `SELECT expire_diagnostic_audit()`)
	return err
}
