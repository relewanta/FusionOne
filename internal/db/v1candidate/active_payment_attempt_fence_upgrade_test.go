package v1candidate

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/testutil"
)

func restoreLegacyCheckoutSchema(t *testing.T, db *sql.DB, activeFence bool) {
	t.Helper()
	_, err := db.Exec(`DROP INDEX one_creating_attempt_per_user; DROP INDEX outstanding_attempts_by_user;
 ALTER TABLE orders DROP COLUMN payment_method;
 ALTER TABLE payment_attempts DROP COLUMN superseded_at,DROP COLUMN invoice_expires_at;`)
	require.NoError(t, err)
	for _, fn := range []string{"immutable_order_terms()", "immutable_attempt_binding()"} {
		body := strings.SplitN(strings.SplitN(schemaSQL, "CREATE FUNCTION "+fn, 2)[1], "CREATE TRIGGER", 2)[0]
		_, err = db.Exec("CREATE OR REPLACE FUNCTION " + fn + body)
		require.NoError(t, err)
	}
	if activeFence {
		_, err = db.Exec(activePaymentAttemptFenceSQL)
		require.NoError(t, err)
	}
}

func TestActivePaymentAttemptFenceUpgradeWithOpenSalesIsIdempotent(t *testing.T) {
	f := testutil.R1PaidDevices(t, InstallFresh)
	ctx := t.Context()
	var role string
	require.NoError(t, f.DB.QueryRow(`SELECT current_user`).Scan(&role))
	sales, err := NewSalesStore(f.DB, time.Now, nil)
	require.NoError(t, err)
	_, err = sales.BeginRestore(ctx)
	require.NoError(t, err)
	restoreLegacyCheckoutSchema(t, f.DB, false)
	catalog, err := catalogHash(ctx, f.DB)
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton`, preActivePaymentAttemptFenceFingerprint(), catalog)
	require.NoError(t, err)
	require.Error(t, VerifyCurrent(ctx, f.DB), "an old schema without the unique fence must not pass runtime verification")

	_, err = f.DB.Exec(`UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	migration := "checkout_migration_" + suffix
	runtime := "checkout_runtime_" + suffix
	migrationRole, runtimeRole := pq.QuoteIdentifier(migration), pq.QuoteIdentifier(runtime)
	exec(t, f.DB, "CREATE ROLE "+migrationRole+" NOLOGIN")
	exec(t, f.DB, "CREATE ROLE "+runtimeRole+" NOLOGIN")
	t.Cleanup(func() {
		exec(t, f.DB, "RESET ROLE")
		exec(t, f.DB, "REASSIGN OWNED BY "+migrationRole+" TO "+pq.QuoteIdentifier(role))
		exec(t, f.DB, "DROP OWNED BY "+migrationRole)
		exec(t, f.DB, "DROP ROLE "+migrationRole+", "+runtimeRole)
	})
	exec(t, f.DB, "GRANT USAGE,CREATE ON SCHEMA public TO "+migrationRole)
	exec(t, f.DB, "GRANT SELECT ON ALL TABLES IN SCHEMA public TO "+migrationRole)
	for _, table := range []string{"orders", "payment_attempts", "schema_fingerprint"} {
		exec(t, f.DB, "ALTER TABLE "+table+" OWNER TO "+migrationRole)
	}
	for _, fn := range []string{"immutable_order_terms()", "immutable_attempt_binding()"} {
		exec(t, f.DB, "ALTER FUNCTION "+fn+" OWNER TO "+migrationRole)
	}
	f.DB.SetMaxOpenConns(1)
	exec(t, f.DB, "SET ROLE "+migrationRole)
	var canAssumeRuntime bool
	require.NoError(t, f.DB.QueryRow(`SELECT pg_has_role(current_user,$1,'USAGE')`, runtime).Scan(&canAssumeRuntime))
	require.False(t, canAssumeRuntime)
	require.NoError(t, UpgradeActivePaymentAttemptFence(ctx, f.DB, runtime))
	require.NoError(t, UpgradeActivePaymentAttemptFence(ctx, f.DB, runtime))
	exec(t, f.DB, "RESET ROLE")
	require.NoError(t, VerifyCurrent(ctx, f.DB))
	var openScopes int
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='open'`).Scan(&openScopes))
	require.Equal(t, 4, openScopes)
	var present bool
	require.NoError(t, f.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE schemaname='public' AND indexname='one_creating_attempt_per_user')`).Scan(&present))
	require.True(t, present)
}

func TestActivePaymentAttemptFenceUpgradePreservesLegacyDuplicatesForResolution(t *testing.T) {
	db, drafts, journal, first, _ := attemptFixtureSQL(t)
	ctx := t.Context()
	saved, err := drafts.Read(ctx, first.OrderID, userA)
	require.NoError(t, err)
	snapshot := saved.Quote.Snapshot()
	second, err := drafts.CreateOrdinary(ctx, DraftCommand{
		ID: id(42), OwnerID: userA, OfferID: snapshot.Terms.OfferID,
		SelectedTermsHash: snapshot.TermsHash, Channel: "web", Devices: snapshot.Devices + 1,
	})
	require.NoError(t, err)
	_, err = journal.Claim(ctx, first)
	require.NoError(t, err)
	restoreLegacyCheckoutSchema(t, db, false)
	_, err = db.Exec(`INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,recovery_context)
	 SELECT $1,$2::uuid,user_id,provider,merchant,'unknown',jsonb_set(recovery_context,'{order_id}',to_jsonb($2::uuid::text),true)
	 FROM payment_attempts WHERE id=$3`, id(43), second.ID, first.ID)
	require.NoError(t, err)
	sales, err := NewSalesStore(db, time.Now, nil)
	require.NoError(t, err)
	_, err = sales.BeginRestore(ctx)
	require.NoError(t, err)
	catalog, err := catalogHash(ctx, db)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2 WHERE singleton`, preActivePaymentAttemptFenceFingerprint(), catalog)
	require.NoError(t, err)
	var role string
	require.NoError(t, db.QueryRow(`SELECT current_user`).Scan(&role))
	require.Error(t, UpgradeActivePaymentAttemptFence(ctx, db, role), "the migration must not guess which old provider invoice is safe to keep")
	var active int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_attempts WHERE user_id=$1 AND state IN ('creating','unknown','pending')`, userA).Scan(&active))
	require.Equal(t, 2, active, "both historical invoices remain intact for explicit resolution")
	var present bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE schemaname='public' AND indexname='one_creating_attempt_per_user')`).Scan(&present))
	require.False(t, present, "failed migration must roll back without installing a partial fence")
}
