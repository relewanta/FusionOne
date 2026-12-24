package r1profile

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/db/v1candidate"
	"testing"
)

func TestCanonicalPaymentCasesSQLOwnerOnlySafeDetails(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, a, f.auth)
	require.NoError(t, err)
	require.NoError(t, ingress.bindBusiness(t.Context(), businessFixturePolicy()))
	f.startup.ingress = ingress.Handler()
	_, err = f.f.DB.Exec(`INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state) VALUES($1,$2,$3,'platega','case_fixture',$4,'terminal')`, uuid.NewString(), f.f.Order, f.f.Owner, uuid.NewString())
	require.NoError(t, err)
	id := uuid.NewString()
	result, err := f.f.DB.Exec(`INSERT INTO payment_inbox(id,provider,merchant,external_tx,status,amount_minor,currency,payload,origin,source_hash,received_at,state,safe_error) SELECT $1,a.provider,a.merchant,a.external_tx,'DISPUTED',o.amount_minor,o.currency,'private signed payload must never appear in response','webhook',repeat('a',64),clock_timestamp(),'resolution_required','provider_case_requires_review' FROM payment_attempts a JOIN orders o ON o.id=a.order_id WHERE a.user_id=$2 AND a.external_tx IS NOT NULL LIMIT 1`, id, f.f.Owner)
	require.NoError(t, err)
	count, err := result.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-cases"), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('cases-owner',$1,'admin') RETURNING id`, string(hash)).Scan(&ownerID))
	path := "/api/admin/payment-cases"
	require.Equal(t, 401, f.request("GET", path, "").Code)
	cookie := supportExistingStaffSecurityFixture(t, f, ownerID, "cases-owner", "fixture-cases")
	w := f.request("GET", path, "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "private signed payload")
	var body struct {
		Items []struct {
			ID          string `json:"id"`
			User        string `json:"user_id"`
			Order       string `json:"order_id"`
			Transaction string `json:"transaction_id"`
			Amount      int64  `json:"amount_minor"`
			Currency    string `json:"currency"`
			AssignedTo  string `json:"assigned_to"`
			DueAt       string `json:"due_at"`
			Overdue     bool   `json:"overdue"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Items, 1)
	v := body.Items[0]
	require.Equal(t, id, v.ID)
	require.Equal(t, f.f.Owner, v.User)
	require.NotEmpty(t, v.Order)
	require.NotEmpty(t, v.Transaction)
	require.Positive(t, v.Amount)
	require.Equal(t, "RUB", v.Currency)
	require.Equal(t, "billing_support", v.AssignedTo)
	require.NotEmpty(t, v.DueAt)
	require.False(t, v.Overdue)
	_, err = f.f.DB.Exec(`INSERT INTO payment_inbox(id,provider,merchant,external_tx,status,amount_minor,currency,payload,origin,source_hash,received_at,state,safe_error) SELECT gen_random_uuid(),a.provider,a.merchant,a.external_tx,'DISPUTED',o.amount_minor,o.currency,'','webhook',repeat(md5(g.n::text),2),date_trunc('second',clock_timestamp()),'resolution_required','provider_case_requires_review' FROM payment_attempts a JOIN orders o ON o.id=a.order_id CROSS JOIN generate_series(1,100) g(n) WHERE a.user_id=$1 AND a.external_tx IS NOT NULL`, f.f.Owner)
	require.NoError(t, err)
	type page struct {
		Items []struct {
			ID         string `json:"id"`
			Status     string `json:"status"`
			Reason     string `json:"reason"`
			AssignedTo string `json:"assigned_to"`
			Overdue    bool   `json:"overdue"`
		} `json:"items"`
		Next string `json:"next_cursor"`
	}
	first := f.request("GET", path, "", cookie)
	require.Equal(t, 200, first.Code)
	var firstPage page
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &firstPage))
	require.Len(t, firstPage.Items, 100)
	require.NotEmpty(t, firstPage.Next)
	second := f.request("GET", path+"?cursor="+firstPage.Next, "", cookie)
	require.Equal(t, 200, second.Code)
	var secondPage page
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &secondPage))
	require.Len(t, secondPage.Items, 1)
	require.Empty(t, secondPage.Next)
	seen := map[string]bool{}
	for _, v := range firstPage.Items {
		seen[v.ID] = true
	}
	require.False(t, seen[secondPage.Items[0].ID], "cursor must not repeat observations across equal timestamps")
	_, err = f.f.DB.Exec(`INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state,created_at,recovery_context)
	 SELECT $1,id,user_id,'platega','unknown_attempt_fixture','unknown',clock_timestamp()-interval '25 hours',
	 jsonb_build_object('version',1,'order_id',id::text,'owner_id',user_id::text) FROM orders WHERE id=$2`, uuid.NewString(), f.f.Order)
	require.NoError(t, err)
	escalated := f.request("GET", path+"?cursor="+firstPage.Next, "", cookie)
	require.Equal(t, 200, escalated.Code)
	require.NoError(t, json.Unmarshal(escalated.Body.Bytes(), &secondPage))
	require.Len(t, secondPage.Items, 2)
	var foundUnknown bool
	for _, item := range secondPage.Items {
		if item.Status == "unknown" {
			foundUnknown = true
			require.Equal(t, "payment_attempt_requires_resolution", item.Reason)
			require.Equal(t, "billing_support", item.AssignedTo)
			require.True(t, item.Overdue)
		}
	}
	require.True(t, foundUnknown, "unresolved attempts without provider IDs must reach the support queue after the SLA")
	require.Equal(t, 400, f.request("GET", path+"?cursor=invalid", "", cookie).Code)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE login='cases-owner'`)
	require.NoError(t, err)
	require.Equal(t, 403, f.request("GET", path, "", cookie).Code)
}
