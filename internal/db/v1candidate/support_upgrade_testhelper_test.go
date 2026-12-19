package v1candidate

import (
	"context"
	"database/sql"
)

// UpgradeSupportTEST is retained only for isolated migration regressions.
func UpgradeSupportTEST(ctx context.Context, db *sql.DB) error {
	return upgradeSupport(ctx, db, false)
}
