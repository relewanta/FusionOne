package r1profile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

// Serving reads/acceptance do not authorize publication, configuration, budgets
// or free grants. All of those retain their existing independent owner gates.
type canonicalLegalAuthority struct{}

// LegalApproval is retained only to decode legacy business settings. It no
// longer authorizes publication; owner confirmation is recorded at publish.
type LegalApproval struct {
	Version   string `json:"version"`
	Reference string `json:"reference"`
}

// canonicalOwnerConfirmedLegalAuthority replaces the old deployment-time
// hash pin. Publication still needs an authenticated owner session and an
// explicit confirmation in the publication command; the canonical archive
// records the immutable content hash and owner audit entry atomically.
type canonicalOwnerConfirmedLegalAuthority struct{}

func (canonicalOwnerConfirmedLegalAuthority) AuthorizeLegalPublication(ctx context.Context, tx *sql.Tx, p actor.Principal, b v1candidate.LegalBundle) error {
	if strings.TrimSpace(b.Seller.ApprovalRef) == "" {
		return actor.ErrForbidden
	}
	return (canonicalOwnerReadAuthority{}).AuthorizeSales(ctx, tx, p, time.Time{})
}

type canonicalPaidConsentAuthority struct{}

func (canonicalPaidConsentAuthority) AuthorizeBenefitConfiguration(ctx context.Context, tx *sql.Tx, p actor.Principal) error {
	return (canonicalOwnerReadAuthority{}).AuthorizeSales(ctx, tx, p, time.Time{})
}

func (canonicalPaidConsentAuthority) AuthorizeBenefitBudget(context.Context, *sql.Tx, actor.Principal, v1candidate.BenefitRequest, catalog.ServerPolicy, int64, bool) error {
	return actor.ErrForbidden
}

func (s *CanonicalIngress) initializePaidConsent(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || decodeRuntimeJSON(string(raw), &request) != nil {
		http.Error(w, "invalid_configuration", http.StatusBadRequest)
		return
	}
	runtime, err := v1candidate.NewLegalBenefitRuntime(r.Context(), s.allocator, canonicalPaidConsentAuthority{}, "owner-paid-consent", time.Second)
	if err == nil {
		err = runtime.InitializePaidConsent(r.Context(), request.ID, request.Reason)
	}
	if err != nil {
		if errors.Is(err, actor.ErrForbidden) {
			http.Error(w, "forbidden", http.StatusForbidden)
		} else {
			http.Error(w, "configuration_failed", http.StatusConflict)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *CanonicalIngress) publishOwnerConfirmedLegal(w http.ResponseWriter, r *http.Request) {
	if s.legalPublisher == nil {
		httputil.RespondError(w, 503, "legal_publication_unavailable")
		return
	}
	var request struct {
		Command   v1candidate.LegalPublishCommand `json:"command"`
		Bundle    v1candidate.LegalBundle         `json:"bundle"`
		Confirmed bool                            `json:"confirmed"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 600*1024))
	if err != nil {
		http.Error(w, "invalid_publication", http.StatusBadRequest)
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&request) != nil || d.Decode(new(any)) != io.EOF || !request.Confirmed {
		http.Error(w, "invalid_publication", http.StatusBadRequest)
		return
	}
	published, err := s.legalPublisher.Publish(r.Context(), request.Command, request.Bundle)
	if err != nil {
		if errors.Is(err, actor.ErrForbidden) {
			http.Error(w, "forbidden", http.StatusForbidden)
		} else {
			http.Error(w, "publication_failed", http.StatusConflict)
		}
		return
	}
	httputil.RespondJSON(w, http.StatusOK, published)
}

type legalDraftView struct {
	Bundle   v1candidate.LegalBundle `json:"bundle"`
	Revision string                  `json:"revision"`
}

func legalDraftRevision(b v1candidate.LegalBundle) (string, error) {
	b.Seller.ApprovalRef = ""
	raw, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func validLegalDraft(b v1candidate.LegalBundle) bool {
	fields := []string{b.Seller.Name, b.Seller.Form, b.Seller.Contact, b.Seller.SettlementProcess, b.Seller.ManualRefundProcess, b.Terms, b.Rules, b.Privacy}
	total := 0
	for i, value := range fields {
		limit := 4096
		if i >= 5 {
			limit = 256 * 1024
		}
		if !utf8.ValidString(value) || len(value) > limit || strings.ContainsRune(value, '\x00') {
			return false
		}
		total += len(value)
	}
	return total <= 480*1024
}

func (s *CanonicalIngress) adminLegalDraft(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	if r.Method == http.MethodGet {
		raw, err := s.security.Settings.Get(r.Context(), businessSettingsKey)
		if errors.Is(err, sql.ErrNoRows) {
			httputil.RespondJSON(w, http.StatusOK, legalDraftView{Bundle: v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Form: "self_employed"}}})
			return
		}
		var settings businessSettings
		if err != nil || len(raw) > 600*1024 || decodeRuntimeJSON(raw, &settings) != nil || (settings.Checkout != nil && settings.Checkout.PayloadKeys != nil) {
			unavailable(w)
			return
		}
		if settings.LegalDraft == nil {
			httputil.RespondJSON(w, http.StatusOK, legalDraftView{Bundle: v1candidate.LegalBundle{Seller: v1candidate.LegalSeller{Form: "self_employed"}}})
			return
		}
		revision, err := legalDraftRevision(*settings.LegalDraft)
		if err != nil {
			unavailable(w)
			return
		}
		httputil.RespondJSON(w, http.StatusOK, legalDraftView{Bundle: *settings.LegalDraft, Revision: revision})
		return
	}
	var request struct {
		Bundle           v1candidate.LegalBundle `json:"bundle"`
		ExpectedRevision string                  `json:"expected_revision"`
	}
	if decodeRuntimeJSONFromRequest(w, r, 600*1024, &request) != nil || !validLegalDraft(request.Bundle) {
		httputil.RespondError(w, http.StatusBadRequest, "invalid_legal_draft")
		return
	}
	request.Bundle.Seller.ApprovalRef = ""
	var out legalDraftView
	err := s.security.WithTx(r.Context(), func(repo *repository.Repository) error {
		if err := repo.LockOwnerSettings(r.Context()); err != nil {
			return err
		}
		var currentRevision string
		var currentSettings businessSettings
		raw, err := repo.Settings.Get(r.Context(), businessSettingsKey)
		if err == nil {
			if len(raw) > 600*1024 || decodeRuntimeJSON(raw, &currentSettings) != nil || (currentSettings.Checkout != nil && currentSettings.Checkout.PayloadKeys != nil) {
				return errors.New("invalid_stored_business_settings")
			}
			if currentSettings.LegalDraft != nil {
				if !validLegalDraft(*currentSettings.LegalDraft) {
					return errors.New("invalid_stored_legal_draft")
				}
				currentRevision, err = legalDraftRevision(*currentSettings.LegalDraft)
				if err != nil {
					return err
				}
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		beforeAuditRevision, err := legalDraftAuditRevision(r.Context(), repo, currentSettings)
		if err != nil {
			return err
		}
		if currentRevision != request.ExpectedRevision {
			return repository.ErrOwnerOperationConflict
		}
		currentSettings.LegalDraft = &request.Bundle
		encoded, err := json.Marshal(currentSettings)
		if err != nil {
			return err
		}
		if err := repo.Settings.Set(r.Context(), businessSettingsKey, string(encoded)); err != nil {
			return err
		}
		if err := repo.BumpOwnerConfigRevision(r.Context(), "settings"); err != nil {
			return err
		}
		afterAuditRevision, err := repo.OwnerRecordRevision(r.Context(), "settings", "singleton", legalSettingsDigest(encoded))
		if err != nil {
			return err
		}
		revision, err := legalDraftRevision(request.Bundle)
		if err != nil {
			return err
		}
		out = legalDraftView{Bundle: request.Bundle, Revision: revision}
		return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "settings", SubjectID: "singleton", Action: "update", BeforeRevision: beforeAuditRevision, AfterRevision: afterAuditRevision, ChangedFields: []string{"legal_draft"}})
	})
	switch {
	case errors.Is(err, actor.ErrForbidden):
		httputil.RespondError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, repository.ErrOwnerOperationConflict):
		httputil.RespondError(w, http.StatusConflict, "legal_draft_revision_conflict")
	case err != nil:
		unavailable(w)
	default:
		httputil.RespondJSON(w, http.StatusOK, out)
	}
}

func legalDraftAuditRevision(ctx context.Context, repo *repository.Repository, settings businessSettings) (string, error) {
	raw, err := json.Marshal(settings)
	if err != nil {
		return "", err
	}
	return repo.OwnerRecordRevision(ctx, "settings", "singleton", legalSettingsDigest(raw))
}

func legalSettingsDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s *CanonicalIngress) adminLegalHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	items, err := s.legal.History(r.Context(), 0)
	if err != nil {
		unavailable(w)
		return
	}
	current, err := s.legal.Current(r.Context())
	if errors.Is(err, sql.ErrNoRows) {
		httputil.RespondJSON(w, http.StatusOK, map[string]any{"items": items, "current_revision": 0, "current_version": ""})
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]any{"items": items, "current_revision": current.Revision, "current_version": current.Version})
}

func (s *CanonicalIngress) adminLegalRevision(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	bundle, hashes, err := s.legal.Revision(r.Context(), r.PathValue("version"))
	if err != nil {
		httputil.RespondError(w, http.StatusNotFound, "legal_revision_unavailable")
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]any{"bundle": bundle, "content_hashes": hashes})
}

func (canonicalLegalAuthority) AuthorizeLegalPublication(context.Context, *sql.Tx, actor.Principal, v1candidate.LegalBundle) error {
	return actor.ErrForbidden
}
func (canonicalLegalAuthority) AuthorizeBenefitConfiguration(context.Context, *sql.Tx, actor.Principal) error {
	return actor.ErrForbidden
}
func (canonicalLegalAuthority) AuthorizeBenefitBudget(ctx context.Context, tx *sql.Tx, p actor.Principal, q v1candidate.BenefitRequest, _ catalog.ServerPolicy, days int64, replay bool) error {
	// BenefitRuntime has already matched the configured worker identity and
	// checked consent, eligibility and the locked pending rule in this tx.
	if p.Kind != actor.Worker || p.Channel != actor.Job || q.Kind != "automation" || q.RuleID == "" || days <= 0 {
		return actor.ErrForbidden
	}
	if replay {
		return nil
	}
	var daily, account int64
	if err := tx.QueryRowContext(ctx, `SELECT daily_limit_days,account_limit_days FROM benefit_rules WHERE id=$1 FOR SHARE`, q.RuleID).Scan(&daily, &account); err != nil {
		return err
	}
	if daily < days || account < days {
		return v1candidate.ErrBenefitBudget
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO benefit_rule_daily_budget(rule_id,utc_day,granted_days) VALUES($1,(transaction_timestamp() AT TIME ZONE 'UTC')::date,0) ON CONFLICT DO NOTHING`, q.RuleID); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE benefit_rule_daily_budget SET granted_days=granted_days+$2::bigint WHERE rule_id=$1 AND utc_day=(transaction_timestamp() AT TIME ZONE 'UTC')::date AND granted_days<=$3::bigint-$2::bigint`, q.RuleID, days, daily)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n != 1 {
		return v1candidate.ErrBenefitBudget
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO benefit_rule_account_budget(rule_id,user_id,granted_days) VALUES($1,$2,0) ON CONFLICT DO NOTHING`, q.RuleID, q.OwnerID); err != nil {
		return err
	}
	res, err = tx.ExecContext(ctx, `UPDATE benefit_rule_account_budget SET granted_days=granted_days+$3::bigint WHERE rule_id=$1 AND user_id=$2 AND granted_days<=$4::bigint-$3::bigint`, q.RuleID, q.OwnerID, days, account)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil {
		return e
	} else if n != 1 {
		return v1candidate.ErrBenefitBudget
	}
	return nil
}

func (s *CanonicalIngress) publicConfig(w http.ResponseWriter, r *http.Request) {
	// This selects the canonical client flow. Purchase options report admission separately.
	view := map[string]any{"r1_checkout": true, "documents_ready": false, "trial_ready": false, "purchase_available": false}
	if s.business != nil {
		available, e := s.business.PurchaseAvailable(r.Context())
		if e != nil {
			unavailable(w)
			return
		}
		view["purchase_available"] = available
	}
	// Public metadata uses only the explicitly configured landing origin. Never
	// substitute an admin/user origin or disclose URL credentials/query data.
	if origin, e := url.Parse(s.c.Config.LandingDomain); e == nil && (origin.Scheme == "https" || origin.Scheme == "http") && origin.Hostname() != "" && origin.User == nil {
		view["landing_url"] = origin.Scheme + "://" + origin.Host + "/"
	}
	p, err := s.legal.Current(r.Context())
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		unavailable(w)
		return
	}
	if err == nil {
		view["documents_ready"] = true
		view["legal_version"] = p.Version
		view["legal_published_at"] = p.PublishedAt
		view["terms_url"] = p.URLs["terms"]
		view["rules_url"] = p.URLs["rules"]
		view["privacy_url"] = p.URLs["privacy"]
	}
	settings, settingsErr := s.security.LoadPublicSettings(r.Context(), s.c.Config)
	if settingsErr != nil {
		unavailable(w)
		return
	}
	view["app_name"] = settings.AppName
	view["vpn_apps"] = settings.VpnApps
	view["support_channel"] = settings.SupportChannel
	view["landing_faq_text"] = settings.LandingFAQText
	view["account_faq_text"] = settings.AccountFAQText
	view["account_faq_enabled"] = settings.AccountFAQEnabled
	// Legacy editable URLs are intentionally ignored by the canonical R1
	// onboarding flow. Only immutable archive links can satisfy its readiness
	// gate or be presented as the published edition.
	// Closed TEST may inspect its own account without inventing legal consent.
	// This is presentation only: all purchase/grant/native guards still apply.
	view["closed_test_readonly"] = s.c.ClosedTest != nil && errors.Is(err, sql.ErrNoRows)
	raw, _ := json.Marshal(view)
	sum := sha256.Sum256(raw)
	revision := hex.EncodeToString(sum[:])
	view["public_revision"] = revision
	w.Header().Set("ETag", `"`+revision+`"`)
	httputil.RespondJSON(w, 200, view)
}

func (s *CanonicalIngress) legalDocument(w http.ResponseWriter, r *http.Request) {
	text, hash, err := s.legal.Document(r.Context(), r.PathValue("version"), r.PathValue("kind"))
	if err != nil {
		httputil.RespondError(w, 404, "document_unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("ETag", `"`+hash+`"`)
	_, _ = io.WriteString(w, text)
}

func (s *CanonicalIngress) consentStatus(ctx context.Context, owner string) (accepted, pending bool, err error) {
	p, err := s.legal.Current(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	err = s.security.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM benefit_consents WHERE user_id=$1 AND version=$2),EXISTS(SELECT 1 FROM benefit_trials WHERE user_id=$1 AND state='pending')`, owner, p.Version).Scan(&accepted, &pending)
	return accepted, accepted && pending, err
}

func (s *CanonicalIngress) acceptAgreements(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("user_token")
	if err != nil {
		unauthorized(w)
		return
	}
	u, claims, err := s.user(r.Context(), cookie.Value)
	if err != nil {
		unauthorized(w)
		return
	}
	var request struct {
		Version string `json:"version"`
		Source  string `json:"source"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || decodeRuntimeJSON(string(raw), &request) != nil {
		httputil.RespondError(w, 400, "invalid_consent")
		return
	}
	if request.Source == "" {
		request.Source = "web"
	}
	if request.Source != "web" && request.Source != "miniapp" {
		httputil.RespondError(w, 400, "invalid_consent")
		return
	}
	if !s.rate(r, "consent:"+u.ID.String(), 10, time.Minute) {
		httputil.RespondError(w, 429, "rate_limited")
		return
	}
	if s.consentSlots == nil {
		unavailable(w)
		return
	}
	select {
	case s.consentSlots <- struct{}{}:
		defer func() { <-s.consentSlots }()
	case <-r.Context().Done():
		unavailable(w)
		return
	}
	runtime, err := v1candidate.NewLegalBenefitRuntime(r.Context(), s.allocator, canonicalLegalAuthority{}, "canonical-consent", time.Second)
	if err != nil {
		unavailable(w)
		return
	}
	err = runtime.AcceptForEpoch(actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: u.ID.String()}), u.ID, request.Version, request.Source, claims.RestoreEpoch)
	if errors.Is(err, auth.ErrRestoreSession) {
		unauthorized(w)
		return
	}
	if errors.Is(err, service.ErrLegalVersionChanged) {
		httputil.RespondError(w, 409, "legal_version_changed")
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	_, pending, err := s.consentStatus(r.Context(), u.ID.String())
	if err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 200, map[string]bool{"success": true, "trial_pending": pending})
}
