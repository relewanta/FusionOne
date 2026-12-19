package r1profile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
)

func (s *CanonicalIngress) saveAdminSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		repository.AppSettings
		ExpectedRevision string `json:"expected_revision"`
	}
	if decodeRuntimeJSONFromRequest(w, r, 1<<20, &req) != nil {
		httputil.RespondError(w, 400, "invalid_settings")
		return
	}
	if !requireCanonicalRevision(req.ExpectedRevision) {
		httputil.RespondError(w, 400, "invalid_settings_revision")
		return
	}
	var saved repository.AppSettings
	var after string
	err := s.security.WithTx(r.Context(), func(repo *repository.Repository) error {
		if err := repo.LockAdminSettings(r.Context()); err != nil {
			return err
		}
		if err := repo.LockOwnerSettings(r.Context()); err != nil {
			return err
		}
		current, err := repository.LoadSettings(r.Context(), repo.Settings, s.c.Config)
		if err != nil {
			return err
		}
		before, err := repo.OwnerRecordRevision(r.Context(), "settings", "singleton", appSettingsDigest(current))
		if err != nil {
			return err
		}
		if before != req.ExpectedRevision {
			return repository.ErrOwnerOperationConflict
		}
		// Trials and approved legal documents have independent R1 owners and
		// publication gates; this presentation editor cannot rewrite them.
		if req.TrialTariffID != current.TrialTariffID || req.TrialEnabled != current.TrialEnabled || req.TrialDays != current.TrialDays || req.TrialDevices != current.TrialDevices || req.TrialBypassGB != current.TrialBypassGB || req.LegalRevision != current.LegalRevision || req.TermsUrl != current.TermsUrl || req.RulesUrl != current.RulesUrl || req.PrivacyUrl != current.PrivacyUrl || req.StorageBackend != current.StorageBackend || req.SupportMediaMaxDays != current.SupportMediaMaxDays || req.SupportMediaMaxSizeMB != current.SupportMediaMaxSizeMB {
			return errIndependentSettings
		}
		if req.GuideArticles == nil {
			req.GuideArticles = current.GuideArticles
		}
		candidate := req.AppSettings
		// The shared validator covers the presentation fields below. Supply the
		// current legal/trial values; those independent values are never stored.
		candidate.TrialTariffID, candidate.TrialEnabled, candidate.TrialDays, candidate.TrialDevices, candidate.TrialBypassGB = "", false, 0, 3, 0
		candidate.LegalRevision, candidate.TermsUrl, candidate.RulesUrl, candidate.PrivacyUrl = current.LegalRevision, current.TermsUrl, current.RulesUrl, current.PrivacyUrl
		if candidate.TermsUrl == "" {
			candidate.TermsUrl = "/api/public/legal/current/terms"
		}
		if candidate.RulesUrl == "" {
			candidate.RulesUrl = "/api/public/legal/current/rules"
		}
		if candidate.PrivacyUrl == "" {
			candidate.PrivacyUrl = "/api/public/legal/current/privacy"
		}
		if candidate.LegalRevision == "" {
			candidate.LegalRevision = "r1"
		}
		if err := admin.ValidateSettings(&candidate); err != nil {
			return err
		}
		if err = repo.ValidateGuideImageReferences(r.Context(), req.GuideArticles); err != nil {
			return err
		}
		apps, err := json.Marshal(req.VpnApps)
		if err != nil {
			return err
		}
		articles, err := json.Marshal(req.GuideArticles)
		if err != nil {
			return err
		}
		values := map[string]string{
			"app_name":            req.AppName,
			"landing_faq_text":    repository.FAQBody(req.LandingFAQText),
			"account_faq_text":    repository.FAQBody(req.AccountFAQText),
			"account_faq_enabled": strconv.FormatBool(req.AccountFAQEnabled),
			"vpn_apps":            string(apps), "support_channel": req.SupportChannel,
			"guide_articles": string(articles),
		}
		if err = repo.Settings.SetMultiple(r.Context(), values); err != nil {
			return err
		}
		if err = repo.BumpOwnerConfigRevision(r.Context(), "settings"); err != nil {
			return err
		}
		saved, err = repository.LoadSettings(r.Context(), repo.Settings, s.c.Config)
		if err != nil {
			return err
		}
		after, err = repo.OwnerRecordRevision(r.Context(), "settings", "singleton", appSettingsDigest(saved))
		if err != nil {
			return err
		}
		fields := changedSettingsFields(current, saved)
		return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "settings", SubjectID: "singleton", Action: "update", BeforeRevision: before, AfterRevision: after, ChangedFields: fields})
	})
	if errors.Is(err, repository.ErrOwnerOperationConflict) {
		httputil.RespondError(w, 409, "settings_revision_conflict")
		return
	}
	if errors.Is(err, errIndependentSettings) {
		httputil.RespondError(w, 409, "trial_and_legal_settings_use_their_r1_publication_controls")
		return
	}
	if errors.Is(err, actor.ErrForbidden) {
		httputil.RespondError(w, 403, "forbidden")
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 200, struct {
		repository.AppSettings
		Revision string `json:"revision"`
	}{saved, after})
}

func requireCanonicalRevision(v string) bool { return len(v) >= 8 && len(v) <= 128 }

func appSettingsDigest(v repository.AppSettings) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func changedSettingsFields(a, b repository.AppSettings) []string {
	fields := make([]string, 0, 7)
	if a.AppName != b.AppName {
		fields = append(fields, "app_name")
	}
	if a.LandingFAQText != b.LandingFAQText {
		fields = append(fields, "landing_faq_text")
	}
	if a.AccountFAQText != b.AccountFAQText {
		fields = append(fields, "account_faq_text")
	}
	if a.AccountFAQEnabled != b.AccountFAQEnabled {
		fields = append(fields, "account_faq_enabled")
	}
	if !reflect.DeepEqual(a.VpnApps, b.VpnApps) {
		fields = append(fields, "vpn_apps")
	}
	if a.SupportChannel != b.SupportChannel {
		fields = append(fields, "support_channel")
	}
	if !reflect.DeepEqual(a.GuideArticles, b.GuideArticles) {
		fields = append(fields, "guide_articles")
	}
	return fields
}

var errIndependentSettings = errors.New("settings_fields_have_independent_r1_authority")
