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
	require.Equal(t, 401, f.request("GET", "/api/admin/legal/draft", "").Code)
	draftGet := f.request("GET", "/api/admin/legal/draft", "", owner)
	require.Equal(t, 200, draftGet.Code, draftGet.Body.String())
	var emptyDraft legalDraftView
	require.NoError(t, json.Unmarshal(draftGet.Body.Bytes(), &emptyDraft))
	require.Empty(t, emptyDraft.Revision)
	draftBundle := v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Name: "fixture seller", Form: "self_employed", Contact: "fixture@example.test", SettlementProcess: "fixture settlement", ManualRefundProcess: "fixture refund"}, Terms: "draft terms", Rules: "draft rules", Privacy: "draft privacy"}
	draftBody, err := json.Marshal(map[string]any{"bundle": draftBundle, "expected_revision": ""})
	require.NoError(t, err)
	savedDraft := f.request("PUT", "/api/admin/legal/draft", string(draftBody), owner)
	require.Equal(t, 200, savedDraft.Code, savedDraft.Body.String())
	require.NoError(t, json.Unmarshal(savedDraft.Body.Bytes(), &emptyDraft))
	require.Len(t, emptyDraft.Revision, 64)
	require.Empty(t, emptyDraft.Bundle.Seller.ApprovalRef, "internal publication evidence is generated at publish time")
	savedRevision := emptyDraft.Revision
	reloadedDraft := f.request("GET", "/api/admin/legal/draft", "", owner)
	require.Equal(t, 200, reloadedDraft.Code, reloadedDraft.Body.String())
	require.NoError(t, json.Unmarshal(reloadedDraft.Body.Bytes(), &emptyDraft))
	require.Equal(t, savedRevision, emptyDraft.Revision)
	require.Equal(t, draftBundle.Terms, emptyDraft.Bundle.Terms)
	draftBundle.Terms = "edited draft terms"
	editBody, err := json.Marshal(map[string]any{"bundle": draftBundle, "expected_revision": savedRevision})
	require.NoError(t, err)
	reeditedDraft := f.request("PUT", "/api/admin/legal/draft", string(editBody), owner)
	require.Equal(t, 200, reeditedDraft.Code, reeditedDraft.Body.String())
	require.NoError(t, json.Unmarshal(reeditedDraft.Body.Bytes(), &emptyDraft))
	require.NotEqual(t, savedRevision, emptyDraft.Revision)
	require.Equal(t, draftBundle.Terms, emptyDraft.Bundle.Terms)
	reloadedDraft = f.request("GET", "/api/admin/legal/draft", "", owner)
	require.Equal(t, 200, reloadedDraft.Code, reloadedDraft.Body.String())
	require.NoError(t, json.Unmarshal(reloadedDraft.Body.Bytes(), &emptyDraft))
	require.Equal(t, draftBundle.Terms, emptyDraft.Bundle.Terms)
	var storedSettingsRaw string
	require.NoError(t, f.f.DB.QueryRow(`SELECT value FROM settings WHERE key=$1`, businessSettingsKey).Scan(&storedSettingsRaw))
	var storedSettings businessSettings
	require.NoError(t, json.Unmarshal([]byte(storedSettingsRaw), &storedSettings))
	require.NotNil(t, storedSettings.ApprovedLegal, "draft saving preserves existing business settings")
	require.NotNil(t, storedSettings.LegalDraft)
	var legalDraftAudits int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='settings' AND subject_id='singleton' AND changed_fields @> '["legal_draft"]'::jsonb`).Scan(&legalDraftAudits))
	require.Equal(t, 2, legalDraftAudits, "both save operations are recorded in the owner audit")
	conflictBody, _ := json.Marshal(map[string]any{"bundle": draftBundle, "expected_revision": "stale"})
	require.Equal(t, 409, f.request("PUT", "/api/admin/legal/draft", string(conflictBody), owner).Code)
	cmd := v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_publication"}
	request := func(b v1candidate.LegalBundle) string {
		data, _ := json.Marshal(map[string]any{"command": cmd, "bundle": b})
		return string(data)
	}
	require.Equal(t, 401, f.request("POST", "/api/admin/legal/publication", request(bundle)).Code)
	changed := bundle
	changed.Terms += " changed"
	require.Equal(t, 400, f.request("POST", "/api/admin/legal/publication", request(changed), owner).Code, "publication requires explicit owner confirmation")
	confirmed := f.request("POST", "/api/admin/legal/publication", `{"command":{"ID":"`+uuid.NewString()+`","Reason":"fixture_owner_confirmed","ExpectedRevision":0},"bundle":{"seller":{"name":"fixture","form":"self_employed","contact":"fixture@example.test","settlement_process":"fixture settlement","manual_refund_process":"fixture refund","approval_ref":"owner_ui_fixture"},"terms":"fixture terms changed","rules":"fixture rules","privacy":"fixture privacy"},"confirmed":true}`, owner)
	require.Equal(t, 200, confirmed.Code, confirmed.Body.String())
	var published v1candidate.LegalPublication
	require.NoError(t, json.Unmarshal(confirmed.Body.Bytes(), &published))
	require.Len(t, published.Version, 64)
	var openedScopes int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='open'`).Scan(&openedScopes))
	require.Zero(t, openedScopes, "legal publication does not open sales")
	history := f.request("GET", "/api/admin/legal/revisions", "", owner)
	require.Equal(t, 200, history.Code, history.Body.String())
	require.Contains(t, history.Body.String(), `"current_version":"`+published.Version+`"`)
	require.Contains(t, history.Body.String(), published.URLs["terms"])
	historicalBundle := f.request("GET", "/api/admin/legal/revisions/"+published.Version, "", owner)
	require.Equal(t, 200, historicalBundle.Code, historicalBundle.Body.String())
	require.Contains(t, historicalBundle.Body.String(), "fixture terms changed")

	// The owner write endpoint cannot create or enable missing trial configuration.
	missingTrialSwitch, err := json.Marshal(map[string]any{"id": uuid.NewString(), "enabled": true, "revision": 0})
	require.NoError(t, err)
	missingRead := f.request("GET", "/api/admin/trial-switch", "", owner)
	require.Equal(t, 409, missingRead.Code, missingRead.Body.String())
	missingWrite := f.request("POST", "/api/admin/trial-switch", string(missingTrialSwitch), owner)
	require.Equal(t, 409, missingWrite.Code, missingWrite.Body.String())
	var missingConfiguration int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM benefit_configuration`).Scan(&missingConfiguration))
	require.Zero(t, missingConfiguration, "neither trial-switch endpoint may invent configuration")

	// Consent is an active R1 endpoint that can queue the initial trial. Without
	// benefit_configuration it must fail closed and create neither consent nor
	// a pending trial.
	userCookie, _ := f.mini(t, 95002)
	userConsent, err := json.Marshal(map[string]string{"version": published.Version, "source": "web"})
	require.NoError(t, err)
	consentResponse := f.request("POST", "/api/user/agreements/accept", string(userConsent), userCookie)
	require.Equal(t, 503, consentResponse.Code, consentResponse.Body.String())
	var userID string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=95002`).Scan(&userID))
	var consents, trials, trialPeriods int
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM benefit_consents WHERE user_id=$1),(SELECT count(*) FROM benefit_trials WHERE user_id=$1),(SELECT count(*) FROM access_periods WHERE user_id=$1 AND source_kind='trial')`, userID).Scan(&consents, &trials, &trialPeriods))
	require.Zero(t, consents)
	require.Zero(t, trials)
	require.Zero(t, trialPeriods)

	// Even a pending row from before the configuration disappeared cannot be
	// consumed by the R1 worker: its due query requires the configuration row.
	_, err = f.f.DB.Exec(`INSERT INTO benefit_consents(user_id,version,source,accepted_at) VALUES($1,$2,'web',NOW())`, userID, published.Version)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO benefit_trials(user_id,consent_version,days,policy_snapshot,state,created_at,next_attempt_at) VALUES($1,$2,3,'{"id":"10000000-0000-4000-8000-000000000101","revision":1,"included_devices":3,"squad_uuids":["10000000-0000-4000-8000-000000000102"]}','pending',NOW(),NOW()-INTERVAL '1 minute')`, userID, published.Version)
	require.NoError(t, err)
	require.NoError(t, f.startup.auth.benefits.Run(t.Context(), 20))
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM access_periods WHERE user_id=$1 AND source_kind='trial'),(SELECT count(*) FROM benefit_trials WHERE user_id=$1 AND state='pending')`, userID).Scan(&trialPeriods, &trials))
	require.Zero(t, trialPeriods)
	require.Equal(t, 1, trials)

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
	var pendingTrials, cancelledTrials int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FILTER (WHERE state='pending'),count(*) FILTER (WHERE state='cancelled') FROM benefit_trials WHERE user_id=$1`, userID).Scan(&pendingTrials, &cancelledTrials))
	require.Zero(t, pendingTrials)
	require.Equal(t, 1, cancelledTrials, "stale trial requests stay closed after paid-consent initialization")

	trialState := f.request("GET", "/api/admin/trial-switch", "", owner)
	require.Equal(t, 200, trialState.Code, trialState.Body.String())
	require.Contains(t, trialState.Body.String(), `"enabled":false`)
	var switchState struct {
		Enabled  bool  `json:"enabled"`
		Revision int64 `json:"revision"`
	}
	require.NoError(t, json.Unmarshal(trialState.Body.Bytes(), &switchState))
	body, err := json.Marshal(map[string]any{
		"id": uuid.NewString(), "enabled": false, "revision": switchState.Revision,
	})
	require.NoError(t, err)
	updated := f.request("POST", "/api/admin/trial-switch", string(body), owner)
	require.Equal(t, 204, updated.Code, updated.Body.String())
	var revision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT trial_enabled,revision FROM benefit_configuration WHERE singleton`).Scan(&enabled, &revision))
	require.False(t, enabled)
	require.EqualValues(t, switchState.Revision+1, revision)

	restarted, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, restarted.close()) })
	f.startup = restarted
	trialState = f.request("GET", "/api/admin/trial-switch", "", owner)
	require.Equal(t, 200, trialState.Code, trialState.Body.String())
	require.Contains(t, trialState.Body.String(), `"enabled":false`)
	require.Contains(t, trialState.Body.String(), `"revision":2`)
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
	_, err = f.f.DB.Exec(`INSERT INTO settings (key,value) VALUES ('terms_url','https://legacy.example.test/terms') ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`)
	require.NoError(t, err)
	config = f.request("GET", "/api/web/config", "")
	require.Equal(t, 200, config.Code)
	require.Contains(t, config.Body.String(), pub.Version)
	require.Contains(t, config.Body.String(), `"documents_ready":true`)
	require.Contains(t, config.Body.String(), pub.URLs["terms"])
	require.NotContains(t, config.Body.String(), "legacy.example.test")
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
