package r1profile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/testutil"
)

// Fresh owned stock services only. Money facts are synthetic; VLESS bytes,
// stock counter observations and the normal authenticated admin path are real.
func verifyOwnedRefundCompensation(t *testing.T, ctx context.Context, f testutil.R1DeviceFixture, s *Startup, drafts *v1candidate.DraftStore, pack, source, token string, scopes []ownedNativeScope) {
	t.Helper()
	const quota = int64(500_000_000)
	type balance struct{ Credit, Used, Raw, Epoch, Grants int64 }
	read := func() balance {
		t.Helper()
		var b balance
		require.NoError(t, f.DB.QueryRow(`SELECT credited_bytes,billable_used_bytes,raw_highwater,counter_epoch,(SELECT count(*) FROM bypass_grants WHERE user_id=$1) FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&b.Credit, &b.Used, &b.Raw, &b.Epoch, &b.Grants))
		return b
	}
	step := func() {
		t.Helper()
		call, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := s.scheduler.RunR1Once(call)
		cancel()
		if !errors.Is(err, v1candidate.ErrQuotaBarrier) {
			require.NoError(t, err)
		}
	}
	settle := func() {
		for range 7 {
			step()
			time.Sleep(5 * time.Second)
		}
	}
	prelude := func() {
		t.Helper()
		stream := measureOwnedStream(t, ctx, token, scopes[1], "/owned-prelude", 8443)
		select {
		case <-stream.End:
		case <-time.After(30 * time.Second):
			t.Fatal("owned bounded refund prelude deadline")
		}
		require.EqualValues(t, 1_048_576, stream.Bytes())
		settle()
	}
	prelude()
	first := read()
	require.Equal(t, quota, first.Credit)
	require.Positive(t, first.Used)
	refund := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at) SELECT $1,order_id,user_id,attempt_id,'refund',amount_minor,currency,$2,'{"fixture":true}','fixture_confirmed_refund',clock_timestamp(),clock_timestamp() FROM financial_events WHERE order_id=$3 AND user_id=$4 AND kind='paid'`, refund, "fixture-confirmed-refund/"+refund, source, f.Owner)
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE orders SET status='refunded' WHERE id=$1`, source)
	require.NoError(t, err)
	step()
	prelude() // Actual access must still work after the confirmed money fact.
	before := read()
	require.Greater(t, before.Used, first.Used)
	require.Less(t, before.Used, int64(10_000_000), "bounded actual bytes, not a claimed synthetic3GB transfer")
	var originalEnd time.Time
	var revision int64
	require.NoError(t, f.DB.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, f.Period).Scan(&originalEnd))
	require.NoError(t, f.DB.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.Owner).Scan(&revision))
	password := uuid.NewString()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO admin_users(login,password_hash,role) VALUES('t038-owned-owner',$1,'admin')`, string(hash))
	require.NoError(t, err)
	request := func(path string, body []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://admin.example.test"+path, bytes.NewReader(body)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://admin.example.test")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		return w
	}
	loginBody, _ := json.Marshal(map[string]string{"login": "t038-owned-owner", "password": password})
	login := request("/api/admin/login", loginBody, nil)
	require.Equal(t, 200, login.Code, login.Body.String())
	cookie := login.Result().Cookies()[0]
	command := v1candidate.OwnerOperationCommand{ID: uuid.NewString(), Action: "refund_compensate", OwnerID: f.Owner, OrderID: source, RefundEventID: refund, UnusedBytes: quota - before.Used, Revision: revision, Reason: "owned_explicit_unused_withdrawal"}
	body, err := json.Marshal(command)
	require.NoError(t, err)
	accepted := false
	for range 16 {
		response := request("/api/admin/operations", body, cookie)
		if response.Code == 200 {
			require.Contains(t, response.Body.String(), `"state":"rights_committed"`)
			accepted = true
			break
		}
		require.Equal(t, 409, response.Code, response.Body.String())
		step()
		time.Sleep(5 * time.Second)
	}
	require.True(t, accepted, "owned source compensation must not be invented while its counter is pending")
	require.Equal(t, 200, request("/api/admin/operations", body, cookie).Code)
	settle()
	withdrawn := read()
	require.Equal(t, before.Used, withdrawn.Used)
	require.Equal(t, withdrawn.Used, withdrawn.Credit)
	require.Equal(t, before.Raw, withdrawn.Raw)
	var end time.Time
	var removed, receipts int64
	require.NoError(t, f.DB.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, f.Period).Scan(&end))
	require.Equal(t, originalEnd, end)
	require.NoError(t, f.DB.QueryRow(`SELECT refunded_unused_bytes FROM bypass_grants WHERE source_order=$1`, source).Scan(&removed))
	require.Equal(t, quota-before.Used, removed)
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='refund_benefit_applied' AND safe_diff->'Command'->>'RefundEventID'=$1`, refund).Scan(&receipts))
	require.EqualValues(t, 1, receipts)
	quote, err := drafts.BypassQuote(ctx, pack)
	require.NoError(t, err)
	topup, err := drafts.CreateBypass(ctx, v1candidate.BypassDraftCommand{ID: uuid.NewString(), OwnerID: f.Owner, PackageID: pack, SelectionHash: quote.Hash(), Channel: "web"})
	require.NoError(t, err)
	seedCanonicalPaidJob(t, &canonicalAuthFixture{f: f, now: time.Now().UTC().Truncate(time.Microsecond)}, orderdto.ReadView{Quote: orderdto.Quote{ID: topup.ID, AmountMinor: topup.Quote.Snapshot().AmountMinor}}, f.Owner)
	for range 2 {
		_, err = s.auth.quota.GrantPaid(ctx, topup.ID, f.Owner)
		require.NoError(t, err)
	}
	topped := read()
	require.Equal(t, quota, topped.Credit-topped.Used)
	require.EqualValues(t, 2, topped.Grants)
	settle()
	prelude()
	t.Logf("actual authenticated operator refund source: used=%d withdrawn=%d remaining0; receipt1/replay; paid_end unchanged; full new quota=%d/grants2 and restored VLESS PASS; synthetic money only, no terminal/fencing claim", before.Used, removed, quota)
}
