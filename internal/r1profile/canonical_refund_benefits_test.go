package r1profile

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestCanonicalRefundBenefitsSQLExplicitOwnerCommandAndCurrentAuthority(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.auth.Now = time.Now
	f.auth.SnapshotRestore = true
	f.cfg.Auth = &f.auth
	f.cfg.Business = businessFixturePolicy()
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes'`)
	require.NoError(t, err)
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-compensation-password"), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerID, moderatorID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('comp-owner',$1,'admin') RETURNING id`, string(hash)).Scan(&ownerID))
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('comp-moderator',$1,'moderator') RETURNING id`, string(hash)).Scan(&moderatorID))
	owner := supportExistingStaffSecurityFixture(t, f, ownerID, "comp-owner", "fixture-compensation-password")
	moderator := supportExistingStaffSecurityFixture(t, f, moderatorID, "comp-moderator", "fixture-compensation-password")
	order, attempt, paid, refund := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	// Synthetic confirmed money/source facts only; no provider/refund API call.
	_, err = f.f.DB.Exec(`INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status) SELECT $1,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,'paid' FROM orders WHERE id=$2`, order, f.f.Order)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state) VALUES($1,$2,$3,'fixture','fixture','terminal')`, attempt, order, f.f.Owner)
	require.NoError(t, err)
	for _, event := range []struct{ id, kind string }{{paid, "paid"}, {refund, "refund"}} {
		_, err = f.f.DB.Exec(`INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) SELECT $1,id,user_id,$2,$3,amount_minor,currency,$4,'{"fixture":true}','fixture_verified',clock_timestamp(),clock_timestamp(),clock_timestamp() FROM orders WHERE id=$5`, event.id, attempt, event.kind, "fixture-money/"+event.id, order)
		require.NoError(t, err)
	}
	_, err = f.f.DB.Exec(`INSERT INTO fulfillment_jobs(order_id,user_id,paid_event_id,state,created_at,updated_at) VALUES($1,$2,$3,'pending',clock_timestamp(),clock_timestamp())`, order, f.f.Owner, paid)
	require.NoError(t, err)
	command := v1candidate.OwnerOperationCommand{ID: uuid.NewString(), Action: "refund_compensate", OwnerID: f.f.Owner, OrderID: order, RefundEventID: refund, Reason: "fixture_explicit_source_decision", Revision: 1}
	encode := func(c v1candidate.OwnerOperationCommand) string {
		raw, err := json.Marshal(c)
		require.NoError(t, err)
		return string(raw)
	}
	view := f.request("GET", "/api/admin/operations?user_id="+f.f.Owner, "", owner)
	require.Equal(t, 200, view.Code, view.Body.String())
	require.Contains(t, view.Body.String(), `"refund_compensate"`)
	require.Contains(t, view.Body.String(), refund)
	require.Equal(t, 401, f.request("POST", "/api/admin/operations", encode(command)).Code)
	require.Equal(t, 403, f.request("POST", "/api/admin/operations", encode(command), moderator).Code)
	for range 2 {
		response := f.request("POST", "/api/admin/operations", encode(command), owner)
		require.Equal(t, 200, response.Code, response.Body.String())
		require.Contains(t, response.Body.String(), `"state":"rights_committed"`)
	}
	var wg sync.WaitGroup
	results := make(chan struct {
		code int
		body string
	}, 3)
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response := f.request("POST", "/api/admin/operations", encode(command), owner)
			results <- struct {
				code int
				body string
			}{response.Code, response.Body.String()}
		}()
	}
	wg.Wait()
	close(results)
	for result := range results {
		require.Equal(t, 200, result.code, result.body)
	}
	var status string
	var originalSources, events, receipts int
	require.NoError(t, f.f.DB.QueryRow(`SELECT status FROM orders WHERE id=$1`, order).Scan(&status))
	require.Equal(t, "refunded", status)
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM access_periods WHERE id=$1),(SELECT count(*) FROM financial_events WHERE order_id=$2),(SELECT count(*) FROM admin_audit WHERE action='refund_benefit_applied' AND safe_diff->'Command'->>'RefundEventID'=$3)`, f.f.Period, order, refund).Scan(&originalSources, &events, &receipts))
	require.Equal(t, 1, originalSources)
	require.Equal(t, 2, events, "rights decision must not create or move money")
	require.Equal(t, 1, receipts)
	changed := command
	changed.UnusedBytes = 1
	require.Equal(t, 409, f.request("POST", "/api/admin/operations", encode(changed), owner).Code)
	changed = command
	changed.ID, changed.OwnerID = uuid.NewString(), f.f.OtherOwner
	require.Equal(t, 409, f.request("POST", "/api/admin/operations", encode(changed), owner).Code)
	changed = command
	changed.ID, changed.Revision = uuid.NewString(), 2
	require.Equal(t, 409, f.request("POST", "/api/admin/operations", encode(changed), owner).Code)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE login='comp-owner'`)
	require.NoError(t, err)
	require.Contains(t, []int{401, 403}, f.request("POST", "/api/admin/operations", encode(command), owner).Code)
}
