package r1profile

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
)

func TestCanonicalApprovedLegalAndPaidConsentOwnerSQL(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	seedCanonicalMonthly(t, f, time.Now().UTC().Truncate(time.Microsecond))
	bundle := v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Name: "fixture", Form: "self_employed", Contact: "fixture@example.test", SettlementProcess: "fixture settlement", ManualRefundProcess: "fixture refund", ApprovalRef: "fixture_approval"}, Terms: "fixture terms", Rules: "fixture rules", Privacy: "fixture privacy"}
	raw, err := json.Marshal(bundle)
	require.NoError(t, err)
	digest := sha256.Sum256(raw)
	approval := LegalApproval{Version: hex.EncodeToString(digest[:]), Reference: bundle.Seller.ApprovalRef}
	settings, err := json.Marshal(businessSettings{ApprovedLegal: &approval})
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO settings (key, value) VALUES ($1, $2)`, businessSettingsKey, string(settings))
	require.NoError(t, err)
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	require.False(t, started.auth.quoteConfigured)
	f.startup = started
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-legal-owner"), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('legal-owner',$1,'admin') RETURNING id`, string(hash)).Scan(&ownerID))
	owner := supportExistingStaffSecurityFixture(t, f, ownerID, "legal-owner", "fixture-legal-owner")
	cmd := v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_publication"}
	request := func(b v1candidate.LegalBundle) string {
		data, _ := json.Marshal(map[string]any{"command": cmd, "bundle": b})
		return string(data)
	}
	require.Equal(t, 401, f.request("POST", "/api/admin/legal/publication", request(bundle)).Code)
	changed := bundle
	changed.Terms += " changed"
	require.Equal(t, 403, f.request("POST", "/api/admin/legal/publication", request(changed), owner).Code)
	require.Equal(t, 200, f.request("POST", "/api/admin/legal/publication", request(bundle), owner).Code)
	consent, _ := json.Marshal(map[string]string{"id": uuid.NewString(), "reason": "fixture_paid_consent"})
	_, err = f.f.DB.Exec(`UPDATE inbound_policy_checks SET state='unknown'`)
	require.NoError(t, err)
	require.Equal(t, 409, f.request("POST", "/api/admin/legal/paid-consent", string(consent), owner).Code)
	_, err = f.f.DB.Exec(`UPDATE inbound_policy_checks SET state='clear'`)
	require.NoError(t, err)
	require.Equal(t, 204, f.request("POST", "/api/admin/legal/paid-consent", string(consent), owner).Code)
	var enabled bool
	var days int
	require.NoError(t, f.f.DB.QueryRow(`SELECT trial_enabled,trial_days FROM benefit_configuration WHERE singleton`).Scan(&enabled, &days))
	require.False(t, enabled)
	require.Zero(t, days)
}

// Publication/configuration authority is synthetic fixture-only; no public
// seller facts or grant budgets are supplied to the serving profile by this test.
type canonicalLegalFixtureAuthority struct{ canonicalLegalAuthority }

func (canonicalLegalFixtureAuthority) AuthorizeLegalPublication(context.Context, *sql.Tx, actor.Principal, v1candidate.LegalBundle) error {
	return nil
}
func (canonicalLegalFixtureAuthority) AuthorizeBenefitConfiguration(context.Context, *sql.Tx, actor.Principal) error {
	return nil
}

func TestCanonicalLegalSQLMiniConfigImmutableDocumentsConsentReplayAndRevision(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	config := f.request("GET", "/api/web/config", "")
	require.Equal(t, 200, config.Code)
	require.Contains(t, config.Body.String(), `"documents_ready":false`)
	require.Contains(t, config.Body.String(), `"r1_checkout":true`)
	cookie, _ := f.mini(t, 95001)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=95001`).Scan(&owner))
	require.Equal(t, 401, f.request("POST", "/api/user/agreements/accept", `{"version":"missing","source":"miniapp"}`).Code)
	require.Equal(t, 503, f.request("POST", "/api/user/agreements/accept", `{"version":"missing","source":"miniapp"}`, cookie).Code)
	offer := seedCanonicalMonthly(t, f, f.now)
	reader, err := v1candidate.NewCatalogReader(t.Context(), f.startup.db)
	require.NoError(t, err)
	terms, err := reader.Select(t.Context(), offer)
	require.NoError(t, err)
	arc, err := v1candidate.NewLegalArchive(t.Context(), f.startup.db, f.auth.Now, canonicalLegalFixtureAuthority{})
	require.NoError(t, err)
	ownerCtx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-owner", Role: "admin"})
	bundle := v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Name: "SYNTHETIC LOCAL SELLER", Form: "self_employed", Contact: "fixture@example.test", SettlementProcess: "SYNTHETIC settlement", ManualRefundProcess: "SYNTHETIC refund", ApprovalRef: "fixture_legal_approval"}, Terms: "SYNTHETIC terms <script>plain text only</script>", Rules: "SYNTHETIC rules", Privacy: "SYNTHETIC privacy"}
	pub, err := arc.Publish(ownerCtx, v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_publication"}, bundle)
	require.NoError(t, err)
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	benefits, err := v1candidate.NewBenefitRuntime(a, canonicalLegalFixtureAuthority{}, "fixture-benefits", time.Second)
	require.NoError(t, err)
	require.NoError(t, benefits.Configure(ownerCtx, uuid.NewString(), "fixture_disabled_trial", 0, v1candidate.BenefitConfiguration{LegalVersion: pub.Version, TrialEnabled: false, TrialDays: 0, Policy: terms.Snapshot().Policy}))
	config = f.request("GET", "/api/web/config", "")
	require.Equal(t, 200, config.Code)
	require.Contains(t, config.Body.String(), pub.Version)
	require.Contains(t, config.Body.String(), `"documents_ready":true`)
	oldETag := config.Header().Get("ETag")
	require.NotEmpty(t, oldETag)
	document := f.request("GET", pub.URLs["terms"], "")
	require.Equal(t, 200, document.Code)
	require.Equal(t, bundle.Terms, document.Body.String())
	require.Equal(t, "text/plain; charset=utf-8", document.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", document.Header().Get("X-Content-Type-Options"))
	require.Equal(t, 404, f.request("GET", "/api/public/legal/"+pub.Version+"/unknown", "").Code)
	me := f.request("GET", "/api/user/me", "", cookie)
	require.Contains(t, me.Body.String(), `"agreements_accepted":false`)
	require.Equal(t, 409, f.request("POST", "/api/user/agreements/accept", `{"version":"stale","source":"miniapp"}`, cookie).Code)
	accept := func(version string) string {
		raw, _ := json.Marshal(map[string]string{"version": version, "source": "miniapp"})
		return string(raw)
	}
	var wg sync.WaitGroup
	codes := make(chan int, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- f.request("POST", "/api/user/agreements/accept", accept(pub.Version), cookie).Code
		}()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		require.Equal(t, 200, code)
	}
	me = f.request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 200, me.Code)
	require.Contains(t, me.Body.String(), `"agreements_accepted":true`)
	require.Contains(t, me.Body.String(), `"trial_pending":false`)
	var consents, periods, events int
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM benefit_consents WHERE user_id=$1),(SELECT count(*) FROM access_periods WHERE user_id=$1),(SELECT count(*) FROM financial_events WHERE user_id=$1)`, owner).Scan(&consents, &periods, &events))
	require.Equal(t, 1, consents)
	require.Zero(t, periods)
	require.Zero(t, events)
	bundle.Terms += "\nSYNTHETIC updated edition"
	next, err := arc.Publish(ownerCtx, v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_revision", ExpectedRevision: 1}, bundle)
	require.NoError(t, err)
	require.Contains(t, f.request("GET", "/api/user/me", "", cookie).Body.String(), `"agreements_accepted":false`)
	require.NotEqual(t, oldETag, f.request("GET", "/api/web/config", "").Header().Get("ETag"))
	require.NotContains(t, f.request("GET", pub.URLs["terms"], "").Body.String(), "updated edition")
	require.Equal(t, 409, f.request("POST", "/api/user/agreements/accept", accept(pub.Version), cookie).Code)
	require.Equal(t, 200, f.request("POST", "/api/user/agreements/accept", accept(next.Version), cookie).Code)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM benefit_consents WHERE user_id=$1`, owner).Scan(&consents))
	require.Equal(t, 2, consents)
	require.Equal(t, 400, f.request("POST", "/api/user/agreements/accept", strings.TrimSuffix(accept(next.Version), "}")+`,"user_id":"other"}`, cookie).Code)
	require.Equal(t, 200, f.request("POST", "/api/user/agreements/accept", `{"version":"`+next.Version+`"}`, cookie).Code, "preserve existing default web source")
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true`)
	require.NoError(t, err)
	require.Equal(t, 503, f.request("POST", "/api/user/agreements/accept", accept(next.Version), cookie).Code)
}
