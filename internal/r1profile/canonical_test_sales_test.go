package r1profile

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"testing"
)

func TestLiveSalesResumeRequiresVerifiedBindingAndSafeState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*canonicalTestSalesAuthority)
		safe   bool
		query  bool
		ok     bool
	}{
		{name: "verified", safe: true, query: true, ok: true},
		{name: "unsafe state", query: true},
		{name: "native unavailable", mutate: func(a *canonicalTestSalesAuthority) { a.native = false }},
		{name: "read only", mutate: func(a *canonicalTestSalesAuthority) { a.policy.Checkout.LiveReadOnly = true }},
		{name: "missing evidence", mutate: func(a *canonicalTestSalesAuthority) { a.policy.Limits.PSPEvidenceRef = "" }},
		{name: "unverified capability", mutate: func(a *canonicalTestSalesAuthority) { a.policy.Checkout.Capabilities.RegistryRecovery = false }},
		{name: "wrong merchant", mutate: func(a *canonicalTestSalesAuthority) { a.config.PlategaMID = "wrong" }},
		{name: "missing configuration", mutate: func(a *canonicalTestSalesAuthority) { a.config = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			mock.ExpectBegin()
			tx, err := db.Begin()
			require.NoError(t, err)
			c := localCheckoutFixture("https://api.payplatform.cc")
			c.Live = true
			c.Capabilities.Scope = "live_t004_t072"
			c.Capabilities.MinimumMinor.Value = 100
			c.Capabilities.ManualReviewMissingID = true
			p := businessFixturePolicy()
			p.Checkout = c
			a := canonicalTestSalesAuthority{policy: p, native: true, config: &config.Config{PlategaMID: c.Capabilities.Merchant, PlategaSecret: strings.Repeat("s", 40)}}
			if tc.mutate != nil {
				tc.mutate(&a)
			}
			if tc.query {
				mock.ExpectQuery("SELECT NOT EXISTS").WithArgs(sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"safe"}).AddRow(tc.safe))
			}
			err = a.VerifySalesResume(t.Context(), tx, "all", time.Now().UTC())
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			mock.ExpectRollback()
			require.NoError(t, tx.Rollback())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestCanonicalTestSalesSQLVerifiedOpenPause(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.auth.SnapshotRestore = true
	seedCanonicalMonthly(t, f, f.now)
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, a, f.auth)
	require.NoError(t, err)
	ingress.nativeFeed = true // component fixture supplies the trusted native binding
	policy := businessFixturePolicy()
	policy.Checkout = localCheckoutFixture("http://127.0.0.1:1")
	require.NoError(t, ingress.bindBusiness(t.Context(), policy))
	f.startup.ingress = ingress.Handler()
	hash, err := bcrypt.GenerateFromPassword([]byte("test-sales-owner"), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('sales-tester',$1,'admin') RETURNING id`, string(hash)).Scan(&ownerID))
	cookie := supportExistingStaffSecurityFixture(t, f, ownerID, "sales-tester", "test-sales-owner")
	for _, mode := range []string{"open", "paused"} {
		var rev int64
		require.NoError(t, f.f.DB.QueryRow(`SELECT revision FROM sales_policy WHERE scope='all'`).Scan(&rev))
		cmd := v1candidate.OwnerOperationCommand{ID: uuid.NewString(), Action: "sales_change", Scope: "all", Mode: mode, Reason: "owner_T095_isolated_simulator", Revision: rev}
		body, _ := json.Marshal(cmd)
		w := f.request("POST", "/api/admin/operations", string(body), cookie)
		require.Equal(t, 200, w.Code, w.Body.String())
		var got string
		require.NoError(t, f.f.DB.QueryRow(`SELECT mode FROM sales_policy WHERE scope='all'`).Scan(&got))
		require.Equal(t, mode, got)

		public := f.request("GET", "/api/web/config", "")
		require.Equal(t, 200, public.Code, public.Body.String())
		var config struct {
			PurchaseAvailable bool              `json:"purchase_available"`
			Tariffs           []json.RawMessage `json:"tariffs"`
		}
		require.NoError(t, json.Unmarshal(public.Body.Bytes(), &config))
		require.Empty(t, config.Tariffs, "R1 sales state is independent of the legacy public tariff list")
		require.Equal(t, mode == "open", config.PurchaseAvailable)
	}
	policy.Checkout.LiveReadOnly = true
	// The same owner must not resume a real-merchant profile through this authority.
	authority := canonicalTestSalesAuthority{policy: policy}
	tx, err := f.f.DB.Begin()
	require.NoError(t, err)
	defer tx.Rollback()
	require.Error(t, authority.VerifySalesResume(t.Context(), tx, "all", f.now))

	live := localCheckoutFixture("https://api.payplatform.cc")
	live.Live = true
	live.Capabilities.Scope = "live_t004_t072"
	live.Capabilities.MinimumMinor.Value = 100
	live.Capabilities.ManualReviewMissingID = true
	policy.Checkout = live
	authority = canonicalTestSalesAuthority{policy: policy, native: true, config: &config.Config{PlategaMID: live.Capabilities.Merchant, PlategaSecret: strings.Repeat("s", 40)}}
	require.NoError(t, authority.VerifySalesResume(t.Context(), tx, "all", f.now))
	// Expiry is exclusive and an unknown policy must fail closed on real SQL.
	require.ErrorIs(t, authority.VerifySalesResume(t.Context(), tx, "all", f.now.Add(time.Hour)), v1candidate.ErrInboundUnsafe)
	_, err = tx.Exec(`UPDATE inbound_policy_checks SET state='unknown'`)
	require.NoError(t, err)
	require.ErrorIs(t, authority.VerifySalesResume(t.Context(), tx, "all", f.now), v1candidate.ErrInboundUnsafe)
	authority.config.PlategaMID = "wrong"
	require.Error(t, authority.VerifySalesResume(t.Context(), tx, "all", f.now))
}
