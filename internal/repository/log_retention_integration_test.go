package repository

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/testutil"
)

func TestDiagnosticAuditRetentionPostgres(t *testing.T) {
	db := testutil.Postgres(t)
	r := New(db)
	var now time.Time
	require.NoError(t, db.QueryRow(`SELECT clock_timestamp()`).Scan(&now))
	old := now.Add(-181 * 24 * time.Hour)
	_, err := db.Exec(`INSERT INTO admin_audit_events(actor_id,actor_login,method,path,subject_id,status_code,created_at) VALUES(7,'fixture','GET','/fixture','',200,$1),(7,'fixture','GET','/fixture','',200,$2)`, old, now)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO owner_domain_audit(actor_id,resource,subject_id,action,reason_code,before_revision,after_revision,changed_fields,operation_id,created_at) VALUES(7,'tariff','10000000-0000-4000-8000-000000000001','create','owner_create','','1','[]','10000000-0000-4000-8000-000000000001',$1),(7,'tariff','10000000-0000-4000-8000-000000000002','create','owner_create','','1','[]','10000000-0000-4000-8000-000000000002',$2),(7,'user_access','10000000-0000-4000-8000-000000000003','update','owner_compensate','1','2','[]','10000000-0000-4000-8000-000000000003',$1)`, old, now)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO user_logs(action,description,created_at) VALUES('payment','protected unclassified source',$1)`, old)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO payments(transaction_id,amount,status,created_at) VALUES('synthetic-retained-payment',101.01,'paid',$1)`, old)
	require.NoError(t, err)
	require.NoError(t, r.ExpireDiagnosticAudit(t.Context()))
	require.NoError(t, r.ExpireDiagnosticAudit(t.Context()))
	var httpAudit, domainAudit, protected, payments int
	require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM admin_audit_events),(SELECT count(*) FROM owner_domain_audit),(SELECT count(*) FROM user_logs),(SELECT count(*) FROM payments)`).Scan(&httpAudit, &domainAudit, &protected, &payments))
	require.Equal(t, 1, httpAudit)
	require.Equal(t, 2, domainAudit)
	require.Equal(t, 1, protected)
	require.Equal(t, 1, payments)
	_, err = db.Exec(`DELETE FROM owner_domain_audit WHERE resource='tariff'`)
	require.Error(t, err, "unexpired audit remains append-only")
	_, err = db.Exec(`UPDATE owner_domain_audit SET actor_id=8 WHERE resource='tariff'`)
	require.Error(t, err)
	_, err = db.Exec(`DELETE FROM owner_domain_audit WHERE resource='user_access'`)
	require.Error(t, err, "source history cannot be deleted by diagnostic policy")
}
