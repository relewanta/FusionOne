package v1candidate

import (
	"database/sql"
	"github.com/google/uuid"
	"testing"
	"time"
)

// Disposable telemetry facts only. The fixture's terminal marker is not a native
// completion receipt and is never consumed by a VPN driver or entitlement writer.
func OperationalAlertPipelineFixture(t *testing.T) (*sql.DB, *VPNQueue, func()) {
	f := newQueueFixture(t, true)
	db := f.a.db
	seedOpenSalesFixture(t, db)
	exec(t, db, `UPDATE account_entitlement_projection SET next_transition_at=$2,due_at=$3 WHERE user_id=$1`, f.c.OwnerID, *f.now, f.now.Add(-400*time.Second))
	attempt := uuid.NewString()
	exec(t, db, `INSERT INTO vpn_write_attempts(id,identity_id,restore_epoch,identity_epoch,generation,desired,phase,started_at) VALUES($1,$2,$3,1,1,'{}','unknown',$4)`, attempt, f.ordinary, f.epoch, f.now.Add(-400*time.Second))
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	exec(t, db, `UPDATE sales_policy SET mode='paused',revision=revision+1 WHERE scope='all'`)
	creating := uuid.NewString()
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,recovery_context) VALUES($1,$2::uuid,$3::uuid,'fixture','fixture','creating',jsonb_build_object('version',1,'order_id',$2::text,'owner_id',$3::text))`, creating, f.c.ID, f.c.OwnerID)
	exec(t, db, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'fixture','synthetic','sales_create_admitted',jsonb_build_object('AttemptID',$2::text))`, uuid.NewString(), creating)
	healthy := func() {
		exec(t, db, `UPDATE account_entitlement_projection SET next_transition_at=$2,due_at=$2 WHERE user_id=$1`, f.c.OwnerID, f.now.Add(time.Hour))
		exec(t, db, `UPDATE vpn_write_attempts SET phase='terminal',terminal_at=$2,terminal_proof='{"synthetic_telemetry_fixture":true}' WHERE id=$1`, attempt, *f.now)
		exec(t, db, `UPDATE security_recovery_state SET recovery_hold=false,revision=revision+1 WHERE singleton`)
		exec(t, db, `UPDATE sales_policy SET mode='open',revision=revision+1 WHERE scope='all'`)
		exec(t, db, `UPDATE payment_attempts SET state='pending' WHERE id=$1`, creating)
	}
	return db, f.q, healthy
}
