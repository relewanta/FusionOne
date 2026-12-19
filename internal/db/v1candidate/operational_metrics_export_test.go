package v1candidate

import (
	"database/sql"
	"github.com/google/uuid"
	"testing"
	"time"
)

// Actual canonical SQL facts for the private HTTP composition test.
func OperationalMetricsHTTPFixture(t *testing.T) (*sql.DB, *VPNQueue, string, string) {
	f := newQueueFixture(t, true)
	db := f.a.db
	seedOpenSalesFixture(t, db)
	exec(t, db, `UPDATE account_entitlement_projection SET next_transition_at=$2,due_at=$3 WHERE user_id=$1`, f.c.OwnerID, *f.now, f.now.Add(-20*time.Second))
	exec(t, db, `INSERT INTO vpn_write_attempts(id,identity_id,restore_epoch,identity_epoch,generation,desired,phase,started_at) VALUES($1,$2,$3,1,1,'{}','unknown',$4)`, uuid.NewString(), f.ordinary, f.epoch, f.now.Add(-40*time.Second))
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	exec(t, db, `UPDATE sales_policy SET mode='paused',revision=revision+1 WHERE scope='all'`)
	create := uuid.NewString()
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,recovery_context) VALUES($1,$2::uuid,$3::uuid,'fixture','fixture','creating',jsonb_build_object('version',1,'order_id',$2::text,'owner_id',$3::text))`, create, f.c.ID, f.c.OwnerID)
	exec(t, db, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES($1,'fixture','synthetic','sales_create_admitted',jsonb_build_object('AttemptID',$2::text))`, uuid.NewString(), create)
	return db, f.q, f.c.OwnerID, f.c.ID
}
