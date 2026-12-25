package v1candidate

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/contracts/integration"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

func seedOpenSalesFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	exec(t, db, `INSERT INTO sales_policy(scope,mode,revision,actor,reason) SELECT scope,'open',1,'fixture','synthetic_only' FROM unnest(ARRAY['all','ordinary_period','device_extension','bypass_pack']) scope ON CONFLICT(scope) DO NOTHING`)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,false,1) ON CONFLICT(singleton) DO NOTHING`, id(9500))
}

func unrelatedPlategaReference(t *testing.T, e payment.ExactContext) string {
	t.Helper()
	e.AttemptID = id(9529)
	body, err := json.Marshal(struct {
		Version    int                  `json:"version"`
		KeyID      string               `json:"key_id"`
		MerchantID string               `json:"merchant_id"`
		Context    payment.ExactContext `json:"context"`
	}{1, "test", checkoutMerchant, e})
	require.NoError(t, err)
	mac := hmac.New(sha256.New, bytes.Repeat([]byte{7}, 32))
	_, _ = mac.Write([]byte("fusion-platega-reference-v1\x00"))
	_, _ = mac.Write(body)
	return "p1." + base64.RawURLEncoding.EncodeToString(body) + "." + hex.EncodeToString(mac.Sum(nil))
}

func TestTestInvoiceSQLSingleDurableDispatch(t *testing.T) {
	db, catalog, drafts, dc, _ := draftFixture(t)
	ctx := context.Background()
	exec(t, db, `UPDATE tariffs SET base_price_minor=100 WHERE id=$1`, dc.OfferID)
	terms, err := catalog.Select(ctx, dc.OfferID)
	require.NoError(t, err)
	dc.SelectedTermsHash, dc.Devices = terms.Hash(), 3
	d, err := drafts.CreateOrdinary(ctx, dc)
	require.NoError(t, err)
	seedOpenSalesFixture(t, db)
	j, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	c := AttemptCommand{id(9510), d.ID, d.OwnerID, "platega", checkoutMerchant, d.Quote.Hash()}
	cfg := payment.ExactConfig{Endpoint: "https://api.payplatform.cc", MerchantID: checkoutMerchant, Secret: "fixture-secret", LiveReadOnlyAuthorized: true, Capabilities: integration.MerchantCapabilities{Provider: "platega", Merchant: checkoutMerchant, Currency: "RUB"}, CurrentPayloadKey: "test", PayloadKeys: map[string][]byte{"test": bytes.Repeat([]byte{7}, 32)}, Timeout: time.Second}
	_, err = NewTestInvoiceCheckout(ctx, j, nil, c, cfg)
	require.Error(t, err, "live test checkout requires the serving consent guard")
	drafts.requireConsent = true
	snapshotCheckout, err := NewTestInvoiceCheckout(ctx, j, nil, c, cfg)
	require.NoError(t, err)
	require.True(t, snapshotCheckout.snapshotRestore)
	checkout, err := NewTestInvoiceCheckout(ctx, j, &recovery.Guard{}, c, cfg)
	require.NoError(t, err)
	require.NotNil(t, checkout)
	drafts.requireConsent = false // Remaining checks use the existing synthetic journal fixture.
	a, err := j.Claim(ctx, c)
	require.NoError(t, err)
	email, err := testInvoiceCustomerEmail(ctx, j, c, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "owner@example.test", email)
	_, err = testInvoiceCustomerEmail(ctx, j, c, userB)
	require.ErrorIs(t, err, ErrAttemptScope)
	e := exactAttemptContext(a)
	require.EqualValues(t, 100, e.AmountMinor)
	require.ErrorIs(t, j.ConsumeTestInvoice(ctx, c, e), ErrAttemptResolution)
	wrong := e
	wrong.AmountMinor++
	require.ErrorIs(t, j.ConsumeTestInvoice(ctx, c, wrong), ErrAttemptScope)
	exec(t, db, `UPDATE sales_policy SET mode='paused',revision=revision+1 WHERE scope='all'`)
	require.ErrorIs(t, j.ConsumeTestInvoice(ctx, c, e), ErrSalesPaused)
	exec(t, db, `UPDATE sales_policy SET mode='open',revision=revision+1 WHERE scope='all'`)
	require.NoError(t, j.admitCreate(ctx, c))
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- j.ConsumeTestInvoice(ctx, c, e) }()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else {
			require.ErrorIs(t, err, ErrAttemptResolution)
		}
	}
	require.Equal(t, 1, success)
	require.NotEqual(t, testInvoiceDispatchAuditID(c.Merchant, c.ID), testInvoiceDispatchAuditID(c.Merchant, id(9511)))
	restarted, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	require.ErrorIs(t, restarted.ConsumeTestInvoice(ctx, c, e), ErrAttemptResolution)
}

func TestT072FencedNoSendRecoveryRequiresExportAndAbsentDispatch(t *testing.T) {
	db, catalog, drafts, dc, now := draftFixture(t)
	ctx := context.Background()
	exec(t, db, `UPDATE tariffs SET base_price_minor=100 WHERE id=$1`, dc.OfferID)
	terms, err := catalog.Select(ctx, dc.OfferID)
	require.NoError(t, err)
	dc.SelectedTermsHash, dc.Devices = terms.Hash(), 3
	d, err := drafts.CreateOrdinary(ctx, dc)
	require.NoError(t, err)
	seedOpenSalesFixture(t, db)
	j, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	c := AttemptCommand{id(9520), d.ID, d.OwnerID, "platega", checkoutMerchant, d.Quote.Hash()}
	a, err := j.Claim(ctx, c)
	require.NoError(t, err)
	require.NoError(t, j.admitCreate(ctx, c))
	require.NoError(t, j.MarkUnknown(ctx, c))
	exportReference := unrelatedPlategaReference(t, exactAttemptContext(a))

	var exportRequests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exportRequests++
		require.Equal(t, "POST", r.Method)
		require.Equal(t, "/transaction/export/json", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		// A complete, independently signed export row for another attempt proves
		// this local attempt is absent. Malformed/unverified rows stay fenced.
		_ = json.NewEncoder(w).Encode([]map[string]string{{"recordId": id(9521), "payload": exportReference}})
	}))
	defer server.Close()
	key := bytes.Repeat([]byte{7}, 32)
	provider, err := payment.NewExactPlatega(payment.ExactConfig{Endpoint: server.URL, MerchantID: checkoutMerchant, Secret: "fixture-secret", Fixture: true, Capabilities: integration.MerchantCapabilities{Provider: "platega", Merchant: checkoutMerchant, Currency: "RUB", Scope: "synthetic"}, CurrentPayloadKey: "test", PayloadKeys: map[string][]byte{"test": key}, Timeout: time.Second})
	require.NoError(t, err)
	from, to := a.CreatedAt.Add(-time.Minute), now.Add(time.Minute)
	proof, err := provider.VerifyTestInvoiceNotSent(ctx, exactAttemptContext(a), from, to)
	require.NoError(t, err)
	require.NoError(t, j.ResolveTestInvoiceNoSend(ctx, c, proof))
	require.NoError(t, j.ResolveTestInvoiceNoSend(ctx, c, proof), "same fenced evidence is idempotent")
	require.Equal(t, 1, exportRequests)
	recovered, err := j.Read(ctx, c.ID, c.OwnerID)
	require.NoError(t, err)
	require.Equal(t, "terminal", recovered.State)
	require.Equal(t, "local_no_send", recovered.ProviderStatus)
	require.Empty(t, recovered.ExternalTx)
	var orderState string
	require.NoError(t, db.QueryRow(`SELECT status FROM orders WHERE id=$1`, c.OrderID).Scan(&orderState))
	require.Equal(t, "draft", orderState)

	// A separately signed empty export still cannot override a durable
	// dispatch marker for that attempt.
	next := c
	next.ID = id(9522)
	a2, err := j.Claim(ctx, next)
	require.NoError(t, err)
	require.NoError(t, j.MarkUnknown(ctx, next))
	proof2, err := provider.VerifyTestInvoiceNotSent(ctx, exactAttemptContext(a2), from, to)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,'checkout','fixture','test_invoice_dispatch',$2,$3)`, testInvoiceDispatchAuditID(next.Merchant, next.ID), `{"attempt_id":"`+next.ID+`"}`, *now)
	require.ErrorIs(t, j.ResolveTestInvoiceNoSend(ctx, next, proof2), ErrAttemptResolution)
	require.Equal(t, 2, exportRequests)
}

type salesFixtureAuthority struct{ revoked, unsafe bool }

func (a *salesFixtureAuthority) AuthorizeSales(_ context.Context, _ *sql.Tx, p actor.Principal, now time.Time) error {
	fingerprint, issued, expires, present := p.StaffSessionProof()
	if a.revoked || !present || fingerprint != "synthetic_session" || issued.After(now) || !expires.After(now) {
		return actor.ErrForbidden
	}
	return nil
}
func (a *salesFixtureAuthority) VerifySalesResume(context.Context, *sql.Tx, string, time.Time) error {
	if a.unsafe {
		return ErrInboundUnsafe
	}
	return nil
}
func salesOwner(now time.Time) context.Context {
	p := (actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-owner", Role: "admin"}).WithStaffSession("synthetic_session", now.Add(-time.Hour), now.Add(time.Hour))
	return actor.WithContext(context.Background(), p)
}
func fixtureSales(t *testing.T, db *sql.DB, now *time.Time) (*SalesStore, context.Context, *salesFixtureAuthority) {
	t.Helper()
	authority := &salesFixtureAuthority{}
	s, err := NewSalesStore(db, func() time.Time { return *now }, authority)
	require.NoError(t, err)
	return s, salesOwner(*now), authority
}
func TestSalesSQLClosedDefaultsOwnerCASAuditAndRecovery(t *testing.T) {
	db, _, drafts, dc, now := draftFixture(t)
	ctx := context.Background()
	d, err := drafts.CreateOrdinary(ctx, dc)
	require.NoError(t, err)
	j, err := NewAttemptJournal(drafts)
	require.NoError(t, err)
	c := AttemptCommand{id(9501), d.ID, d.OwnerID, "fixture", "fixture", d.Quote.Hash()}
	_, err = j.Claim(ctx, c)
	require.ErrorIs(t, err, ErrSalesPaused)
	s, owner, auth := fixtureSales(t, db, now)
	require.NoError(t, s.Prepare(ctx))
	require.NoError(t, s.Prepare(ctx))
	_, err = j.Claim(ctx, c)
	require.ErrorIs(t, err, ErrSalesPaused)
	// Missing recovery state is closed even when trusted resume safety is clear.
	change := SalesChange{id(9502), "all", "open", "owner_resume", 1}
	_, err = s.Change(owner, change)
	require.ErrorIs(t, err, ErrSalesPaused)
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,false,1)`, id(9500))
	moderator := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.Telegram, ID: "moderator", Role: "moderator"})
	_, err = s.Change(moderator, change)
	require.ErrorIs(t, err, actor.ErrForbidden)
	auth.revoked = true
	_, err = s.Change(owner, change)
	require.ErrorIs(t, err, actor.ErrForbidden)
	auth.revoked = false
	auth.unsafe = true
	_, err = s.Change(owner, change)
	require.ErrorIs(t, err, ErrInboundUnsafe)
	auth.unsafe = false
	p, err := s.Change(owner, change)
	require.NoError(t, err)
	require.EqualValues(t, 2, p.Revision)
	replay, err := s.Change(owner, change)
	require.NoError(t, err)
	require.Equal(t, p, replay)
	conflict := change
	conflict.ID = id(9503)
	_, err = s.Change(owner, conflict)
	require.ErrorIs(t, err, ErrSalesRevision)
	_, err = s.Change(owner, SalesChange{id(9504), "ordinary_period", "open", "owner_resume", 1})
	require.ErrorIs(t, err, orderdraft.ErrInvalid, "per-kind controls are no longer writable")
	_, err = j.Claim(ctx, c)
	require.NoError(t, err)
	// Restart/Prepare preserves the persisted mode, no implicit reopen.
	require.NoError(t, s.EnterRecovery(ctx, id(9510)))
	require.NoError(t, s.Prepare(ctx))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='recovery_hold'`).Scan(&count))
	require.Equal(t, 4, count)
	_, err = s.Change(owner, SalesChange{id(9511), "all", "open", "owner_resume", 3})
	require.ErrorIs(t, err, ErrSalesPaused)
	_, err = db.Exec(`UPDATE sales_policy SET revision=1 WHERE scope='all'`)
	require.Error(t, err)
	_, err = db.Exec(`DELETE FROM sales_policy WHERE scope='all'`)
	require.Error(t, err)
}

func TestSalesCanOpenUsesCanonicalAdmissionGate(t *testing.T) {
	db, _, _, _, now := draftFixture(t)
	ctx := context.Background()
	sales, _, _ := fixtureSales(t, db, now)
	require.NoError(t, sales.Prepare(ctx))
	open, err := sales.CanOpen(ctx, "ordinary_period")
	require.NoError(t, err)
	require.False(t, open, "new sales policies start closed")

	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,false,1)`, id(9520))
	exec(t, db, `UPDATE sales_policy SET mode='open',revision=revision+1 WHERE scope='all'`)
	open, err = sales.CanOpen(ctx, "ordinary_period")
	require.NoError(t, err)
	require.True(t, open)
	open, err = sales.CanOpen(ctx, "bypass_pack")
	require.NoError(t, err)
	require.True(t, open, "the one global control admits every purchase kind")

	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true,revision=revision+1`)
	open, err = sales.CanOpen(ctx, "ordinary_period")
	require.NoError(t, err)
	require.False(t, open, "recovery hold closes the canonical admission gate")
	open, err = sales.CanOpen(ctx, "invalid_scope")
	require.NoError(t, err)
	require.False(t, open)
}

func TestSalesSQLAllKindsChannelsAndPreparedCreateRecheck(t *testing.T) {
	for _, kind := range []string{"ordinary_period", "device_extension", "bypass_pack"} {
		t.Run(kind, func(t *testing.T) {
			var db *sql.DB
			var drafts *DraftStore
			var d Draft
			var now *time.Time
			var err error
			var makeDraft func(string, int) (Draft, error)
			switch kind {
			case "ordinary_period":
				var dc DraftCommand
				db, _, drafts, dc, now = draftFixture(t)
				d, err = drafts.CreateOrdinary(context.Background(), dc)
				makeDraft = func(ch string, n int) (Draft, error) {
					dc.ID = id(n)
					dc.Channel = ch
					return drafts.CreateOrdinary(context.Background(), dc)
				}
			case "device_extension":
				var ac AddonDraftCommand
				db, drafts, _, _, ac, now = addonDraftFixture(t)
				d, err = drafts.CreateAddon(context.Background(), ac)
				makeDraft = func(ch string, n int) (Draft, error) {
					ac.ID = id(n)
					ac.Channel = ch
					return drafts.CreateAddon(context.Background(), ac)
				}
			case "bypass_pack":
				var bc BypassDraftCommand
				db, drafts, bc, now = bypassDraftFixture(t)
				d, err = drafts.CreateBypass(context.Background(), bc)
				makeDraft = func(ch string, n int) (Draft, error) {
					bc.ID = id(n)
					bc.Channel = ch
					return drafts.CreateBypass(context.Background(), bc)
				}
			}
			require.NoError(t, err)
			seedOpenSalesFixture(t, db)
			s, owner, _ := fixtureSales(t, db, now)
			j, err := NewAttemptJournal(drafts)
			require.NoError(t, err)
			c := AttemptCommand{id(9520), d.ID, d.OwnerID, "fixture", "fixture", d.Quote.Hash()}
			_, err = j.Claim(context.Background(), c)
			require.NoError(t, err)
			_, err = s.Change(owner, SalesChange{id(9521), "all", "paused", "owner_pause", 1})
			require.NoError(t, err)
			require.ErrorIs(t, j.admitCreate(context.Background(), c), ErrSalesPaused, "prepared is not an irrevocable transport admission")
			require.NoError(t, j.abortUnsent(context.Background(), c))
			// Same persisted, stale draft through every currently supported channel.
			// Channel does not authorize commerce or bypass the common journal guard.
			for i, ch := range []string{"web", "miniapp", "telegram", "operator"} {
				channelDraft, e := makeDraft(ch, 9540+i)
				require.NoError(t, e)
				c.OrderID = channelDraft.ID
				c.SnapshotHash = channelDraft.Quote.Hash()
				c.ID = id(9530 + i)
				_, err = j.Claim(context.Background(), c)
				require.ErrorIs(t, err, ErrSalesPaused)
			}
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='sales_create_admitted'`).Scan(&n))
			require.Zero(t, n)
		})
	}
}

type blockedSalesTransport struct {
	CheckoutTransport
	entered, release chan struct{}
}

func (p *blockedSalesTransport) Create(ctx context.Context, c payment.ExactContext, observe func(string, string, time.Time) error) (recovery.Invoice, error) {
	close(p.entered)
	select {
	case <-ctx.Done():
		return recovery.Invoice{}, ctx.Err()
	case <-p.release:
	}
	return p.CheckoutTransport.Create(ctx, c, observe)
}
func TestSalesSQLActualCreateBeforePauseRemainsVisibleAndPollContinues(t *testing.T) {
	db, checkout, j, c, sim, _, now := checkoutFixture(t, true)
	s, owner, _ := fixtureSales(t, db, now)
	transport := &blockedSalesTransport{checkout.provider, make(chan struct{}), make(chan struct{})}
	checkout.provider = transport
	result := make(chan error, 1)
	go func() { _, err := checkout.Open(context.Background(), c); result <- err }()
	select {
	case <-transport.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("transport not entered")
	}
	_, err := s.Change(owner, SalesChange{id(9550), "all", "paused", "owner_pause", 1})
	require.NoError(t, err)
	inFlight, err := s.InFlight(owner, 100)
	require.NoError(t, err)
	require.Len(t, inFlight, 1)
	require.Equal(t, c.ID, inFlight[0].AttemptID)
	require.Equal(t, 10*time.Second, inFlight[0].Deadline.Sub(inFlight[0].AdmittedAt))
	require.Zero(t, sim.creates.Load(), "admitted dispatch may still reach PSP after pause commit")
	close(transport.release)
	require.NoError(t, <-result)
	require.EqualValues(t, 1, sim.creates.Load())
	_, err = checkout.Resolve(context.Background(), c)
	require.NoError(t, err)
	require.EqualValues(t, 1, sim.creates.Load())
	// A repeated Open polls existing pending URL, never creates again.
	_, err = checkout.Open(context.Background(), c)
	require.NoError(t, err)
	require.EqualValues(t, 1, sim.creates.Load())
	inFlight, err = s.InFlight(owner, 100)
	require.NoError(t, err)
	require.Empty(t, inFlight)
	// Actual paid lookup and the durable money event are NOT gated by pause.
	m, err := NewMoneyStore(j)
	require.NoError(t, err)
	sim.mode.Store("confirmed")
	status := verifiedMoney(t, m, transport.CheckoutTransport.(*payment.ExactPlatega), c)
	_, err = m.RecordVerified(context.Background(), status, ServerPaidTime{Provider: c.Provider, Merchant: c.Merchant, Transaction: checkoutTx, Reference: "fixture_paid", PaidAt: *now, Known: true})
	require.NoError(t, err)
}
func TestSalesSQLPauseBeforeCreateHasZeroRemoteCallsAndNoBlindRestart(t *testing.T) {
	db, checkout, j, c, sim, _, now := checkoutFixture(t, true)
	s, owner, _ := fixtureSales(t, db, now)
	_, err := s.Change(owner, SalesChange{id(9560), "all", "paused", "owner_pause", 1})
	require.NoError(t, err)
	_, err = checkout.Open(context.Background(), c)
	require.ErrorIs(t, err, ErrSalesPaused)
	require.Zero(t, sim.creates.Load())
	_, err = s.Change(owner, SalesChange{id(9561), "all", "open", "owner_resume", 2})
	require.NoError(t, err)
	_, err = j.Claim(context.Background(), c)
	require.NoError(t, err)
	require.NoError(t, j.admitCreate(context.Background(), c))
	require.ErrorIs(t, j.admitCreate(context.Background(), c), ErrAttemptResolution)
	// Simulated crash between admission and send: missing observation is NOT
	// authoritative no-charge proof. A reconstructed coordinator never reissues.
	restored, err := NewCheckout(j, checkout.guard, checkout.provider)
	require.NoError(t, err)
	_, err = restored.Open(context.Background(), c)
	require.ErrorIs(t, err, ErrAttemptResolution)
	require.Zero(t, sim.creates.Load())
	require.NoError(t, j.MarkUnknown(context.Background(), c))
	_, err = restored.Open(context.Background(), c)
	require.ErrorIs(t, err, ErrAttemptResolution)
	require.Zero(t, sim.creates.Load())
}
func TestSalesSQLConcurrentPauseLinearizesAdmissionAndRollsBackAuditFault(t *testing.T) {
	db, _, j, c, now := attemptFixtureSQL(t)
	ctx := context.Background()
	s, owner, _ := fixtureSales(t, db, now)
	_, err := j.Claim(ctx, c)
	require.NoError(t, err)
	var wg sync.WaitGroup
	start := make(chan struct{})
	admit := make(chan error, 1)
	stop := make(chan error, 1)
	wg.Add(2)
	go func() { defer wg.Done(); <-start; admit <- j.admitCreate(ctx, c) }()
	go func() {
		defer wg.Done()
		<-start
		_, e := s.Change(owner, SalesChange{id(9570), "all", "paused", "owner_pause", 1})
		stop <- e
	}()
	close(start)
	wg.Wait()
	require.NoError(t, <-stop)
	err = <-admit
	require.True(t, err == nil || err == ErrSalesPaused)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='sales_create_admitted'`).Scan(&count))
	if err == nil {
		require.Equal(t, 1, count)
	} else {
		require.Zero(t, count)
	}
	require.ErrorIs(t, j.admitCreate(ctx, c), ErrSalesPaused)
	exec(t, db, `CREATE FUNCTION fail_sales_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='sales_policy_changed' THEN RAISE EXCEPTION 'fixture fault'; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_sales_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_sales_audit()`)
	_, err = s.Change(owner, SalesChange{id(9571), "all", "open", "owner_resume", 2})
	require.Error(t, err)
	var mode string
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT mode,revision FROM sales_policy WHERE scope='all'`).Scan(&mode, &revision))
	require.Equal(t, "paused", mode)
	require.EqualValues(t, 2, revision)
	_, err = s.Change(owner, SalesChange{id(9572), "invalid", "paused", "reason", 1})
	require.ErrorIs(t, err, orderdraft.ErrInvalid)
}

func TestSalesSQLGlobalSwitchUpdatesAllScopes(t *testing.T) {
	db, _, _, _, now := draftFixture(t)
	s, owner, _ := fixtureSales(t, db, now)
	require.NoError(t, s.Prepare(context.Background()))
	exec(t, db, `INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,revision) VALUES(true,$1,false,1)`, id(9600))
	_, err := s.Change(owner, SalesChange{id(9601), "all", "open", "fixture_open", 1})
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='open' AND revision=2`).Scan(&count))
	require.Equal(t, 4, count)
	_, err = s.Change(owner, SalesChange{id(9602), "all", "paused", "fixture_pause", 2})
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='paused' AND revision=3`).Scan(&count))
	require.Equal(t, 4, count)
}
