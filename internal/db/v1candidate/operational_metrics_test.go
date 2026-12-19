package v1candidate

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestOperationalMetricsSQLCanonicalDueUnknownHoldPausedAndNoMutation(t *testing.T) {
	f := newQueueFixture(t, true)
	db := f.a.db
	seedOpenSalesFixture(t, db)
	before, err := f.q.ReadOperationalMetrics(t.Context())
	require.NoError(t, err)
	require.False(t, before.SecurityRecoveryHold)
	require.Zero(t, before.RemoteUnknown)
	// The original due_at is older than the next restrictive transition: report
	// original lag, not a reset retry timestamp. Equality is due, future is not.
	due := f.now.Add(-20 * time.Second)
	exec(t, db, `UPDATE account_entitlement_projection SET next_transition_at=$2,due_at=$3 WHERE user_id=$1`, f.c.OwnerID, *f.now, due)
	attempt := uuid.NewString()
	exec(t, db, `INSERT INTO vpn_write_attempts(id,identity_id,restore_epoch,identity_epoch,generation,desired,phase,started_at) VALUES($1,$2,$3,1,1,'{}','unknown',$4)`, attempt, f.ordinary, f.epoch, f.now.Add(-40*time.Second))
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	exec(t, db, `UPDATE sales_policy SET mode='paused',revision=revision+1 WHERE scope='all'`)
	create := uuid.NewString()
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,recovery_context) VALUES($1,$2::uuid,$3::uuid,'fixture','fixture','creating',jsonb_build_object('version',1,'order_id',$2::text,'owner_id',$3::text))`, create, f.c.ID, f.c.OwnerID)
	exec(t, db, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'fixture','synthetic','sales_create_admitted',jsonb_build_object('AttemptID',$2::text))`, uuid.NewString(), create)
	snapshot := func() string {
		var raw string
		require.NoError(t, db.QueryRow(`SELECT jsonb_build_object('security',(SELECT jsonb_agg(to_jsonb(s)) FROM security_recovery_state s),'sales',(SELECT jsonb_agg(to_jsonb(s) ORDER BY scope) FROM sales_policy s),'money',(SELECT jsonb_agg(to_jsonb(f) ORDER BY id) FROM financial_events f))::text`).Scan(&raw))
		return raw
	}
	old := snapshot()
	v, err := f.q.ReadOperationalMetrics(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 1, v.DueAccounts)
	require.Equal(t, 20.0, v.DueOldestSeconds)
	require.EqualValues(t, 1, v.RemoteUnknown)
	require.Equal(t, 40.0, v.RemoteUnknownOldestSeconds)
	require.True(t, v.SecurityRecoveryHold)
	require.EqualValues(t, 1, v.SalesPausedScopes)
	require.EqualValues(t, 1, v.CheckoutInFlight)
	require.EqualValues(t, 1, v.PaidUnapplied)
	require.GreaterOrEqual(t, v.PaidOldestSeconds, 0.0)
	require.JSONEq(t, old, snapshot(), "telemetry cannot release hold/change policy/money")
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	for _, secret := range []string{f.c.OwnerID, f.c.ID, attempt, create, "fixture/", "http", "token"} {
		require.NotContains(t, string(raw), secret)
	}
	exec(t, db, `UPDATE account_entitlement_projection SET next_transition_at=$2,due_at=$2 WHERE user_id=$1`, f.c.OwnerID, f.now.Add(time.Microsecond))
	v, err = f.q.ReadOperationalMetrics(t.Context())
	require.NoError(t, err)
	require.Zero(t, v.DueAccounts)
	require.Zero(t, v.DueOldestSeconds)
}
func TestOperationalMetricsSQLMissingPrimaryPolicyNeverLooksHealthy(t *testing.T) {
	var missing *VPNQueue
	_, err := missing.ReadOperationalMetrics(t.Context())
	require.Error(t, err)
	f := newQueueFixture(t, false)
	// Missing policy inventory is not an all-open/zero metric.
	_, err = f.q.ReadOperationalMetrics(t.Context())
	require.Error(t, err)
	seedOpenSalesFixture(t, f.a.db)
	require.NoError(t, f.a.db.Close())
	_, err = f.q.ReadOperationalMetrics(t.Context())
	require.Error(t, err)
}
