package r1profile

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/lib/pq"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
)

var errQuoteSettingsSchema = errors.New("business settings schema upgrade required")

func (s *CanonicalIngress) adminQuoteSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	type view struct {
		quoteSettings
		Revision        string `json:"revision"`
		RestartRequired bool   `json:"restart_required"`
	}
	var out view
	var req struct {
		quoteSettings
		ExpectedRevision string `json:"expected_revision"`
	}
	write := r.Method == http.MethodPut
	if write && (decodeRuntimeJSONFromRequest(w, r, 4096, &req) != nil || !req.quoteSettings.valid() || !requireCanonicalRevision(req.ExpectedRevision)) {
		httputil.RespondError(w, 400, "invalid_quote_settings")
		return
	}
	ctx := r.Context()
	err := s.security.WithTx(ctx, func(repo *repository.Repository) error {
		if err := repo.LockOwnerSettings(ctx); err != nil {
			return err
		}
		current, _, err := readQuoteSettings(ctx, repo.Settings, s.quoteDefaults)
		if err != nil {
			return err
		}
		record := func(q quoteSettings) (string, error) {
			raw, err := json.Marshal(q)
			if err != nil {
				return "", err
			}
			return repo.OwnerRecordRevision(ctx, "settings", "singleton", fmt.Sprintf("%x", sha256.Sum256(raw)))
		}
		before, err := record(current)
		if err != nil {
			return err
		}
		out = view{quoteSettings: current, Revision: before, RestartRequired: current != s.quoteDefaults}
		if !write {
			return nil
		}
		if req.ExpectedRevision != before {
			return repository.ErrOwnerOperationConflict
		}
		raw, err := json.Marshal(req.quoteSettings)
		if err != nil {
			return err
		}
		if err := repo.Settings.Set(ctx, quoteSettingsKey, string(raw)); err != nil {
			var check *pq.Error
			if errors.As(err, &check) && check.Code == "23514" && check.Constraint == "settings_key_check" {
				return errQuoteSettingsSchema
			}
			return err
		}
		if err := repo.BumpOwnerConfigRevision(ctx, "settings"); err != nil {
			return err
		}
		after, err := record(req.quoteSettings)
		if err != nil {
			return err
		}
		out = view{quoteSettings: req.quoteSettings, Revision: after, RestartRequired: req.quoteSettings != s.quoteDefaults}
		return repo.WriteOwnerAudit(ctx, repository.OwnerAudit{
			Resource: "settings", SubjectID: "singleton", Action: "update",
			BeforeRevision: before, AfterRevision: after, ChangedFields: []string{quoteSettingsKey},
		})
	})
	switch {
	case errors.Is(err, errQuoteSettingsSchema):
		httputil.RespondError(w, 409, "business_settings_schema_upgrade_required")
	case errors.Is(err, actor.ErrForbidden):
		httputil.RespondError(w, 403, "forbidden")
	case errors.Is(err, repository.ErrOwnerOperationConflict):
		httputil.RespondError(w, 409, "settings_revision_conflict")
	case err != nil:
		unavailable(w)
	default:
		httputil.RespondJSON(w, 200, out)
	}
}
