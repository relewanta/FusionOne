package r1profile

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/httputil"
)

type canonicalAdminTariffDTO struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	Price            float64  `json:"price"`
	DurationDays     int64    `json:"duration_days"`
	IncludedDevices  int64    `json:"included_devices"`
	ExtraDevicePrice float64  `json:"extra_device_price"`
	IsActive         bool     `json:"is_active"`
	SortOrder        int64    `json:"sort_order"`
	SquadUUIDs       []string `json:"squad_uuids"`
	ExpectedRevision string   `json:"expected_revision"`
	Revision         string   `json:"revision,omitempty"`
	SaleState        string   `json:"sale_state,omitempty"`
}

func (s *CanonicalIngress) adminTariffMutation(w http.ResponseWriter, r *http.Request) {
	db := s.security.DB()
	if r.Method == http.MethodPost {
		var req canonicalAdminTariffDTO
		if decodeRuntimeJSONFromRequest(w, r, 16<<10, &req) != nil || validateCanonicalAdminTariff(req) != nil {
			httputil.RespondError(w, 400, "invalid_tariff")
			return
		}
		if req.IsActive {
			httputil.RespondError(w, 409, "paid_tariff_requires_guarded_publication")
			return
		}
		id := uuid.NewString()
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			unavailable(w)
			return
		}
		defer tx.Rollback()
		if err = authorizeCanonicalOwner(r.Context(), tx); err != nil {
			httputil.RespondError(w, 403, "forbidden")
			return
		}
		if _, err = tx.ExecContext(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`); err != nil {
			unavailable(w)
			return
		}
		initializedPolicy, err := ensureCanonicalTariffPolicy(r.Context(), tx, req.SquadUUIDs)
		if err != nil {
			unavailable(w)
			return
		}
		if !canonicalTariffSquadsMatch(r.Context(), tx, req.SquadUUIDs) {
			httputil.RespondError(w, 409, "tariff_squads_are_shared_product_policy")
			return
		}
		if initializedPolicy {
			var policyID string
			if err = tx.QueryRowContext(r.Context(), `SELECT id::text FROM product_policy WHERE singleton`).Scan(&policyID); err != nil {
				unavailable(w)
				return
			}
			if err = writeCanonicalAdminAudit(r.Context(), tx, "tariff_product_policy_initialize", map[string]any{"policy_id": policyID, "squad_uuids": req.SquadUUIDs}); err != nil {
				unavailable(w)
				return
			}
		}
		minor, extra := tariffMinor(req.Price), tariffMinor(req.ExtraDevicePrice)
		if minor < 1 || extra < 0 {
			httputil.RespondError(w, 400, "invalid_tariff_price")
			return
		}
		// Preserve the confirmed half-up per-second contract at exact cent precision.
		rate, _ := json.Marshal(struct {
			Rate     int64  `json:"rate_minor"`
			Basis    int64  `json:"basis_seconds"`
			Minimum  int64  `json:"psp_minimum_minor"`
			Rounding string `json:"rounding_policy"`
		}{extra, req.DurationDays * 86400, 100, "half_up"})
		var result sql.Result
		if result, err = tx.ExecContext(r.Context(), `INSERT INTO tariffs(id,policy_id,duration_days,base_price_minor,included_devices,extra_seat_rate,currency,sale_state,revision)
 SELECT $1,id,$2,$3,$4,$5,'RUB','draft',1 FROM product_policy WHERE singleton`, id, req.DurationDays, minor, req.IncludedDevices, string(rate)); err != nil {
			unavailable(w)
			return
		}
		if n, e := result.RowsAffected(); e != nil || n != 1 {
			unavailable(w)
			return
		}
		if _, err = tx.ExecContext(r.Context(), `INSERT INTO tariff_editor_fields(tariff_id,display_name,description,sort_order) VALUES($1,$2,$3,$4)`, id, strings.TrimSpace(req.Name), strings.TrimSpace(req.Description), req.SortOrder); err != nil {
			unavailable(w)
			return
		}
		if err = writeCanonicalAdminAudit(r.Context(), tx, "tariff_create", map[string]any{"tariff_id": id, "duration_days": req.DurationDays}); err != nil {
			unavailable(w)
			return
		}
		if err = tx.Commit(); err != nil {
			unavailable(w)
			return
		}
		req.ID, req.Revision, req.SaleState = id, "1", "draft"
		httputil.RespondJSON(w, 201, req)
		return
	}
	idText := r.PathValue("id")
	id, parseErr := uuid.Parse(idText)
	if parseErr != nil || id == uuid.Nil || id.String() != idText {
		httputil.RespondError(w, 400, "invalid_tariff_id")
		return
	}
	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		unavailable(w)
		return
	}
	defer tx.Rollback()
	if err = authorizeCanonicalOwner(r.Context(), tx); err != nil {
		httputil.RespondError(w, 403, "forbidden")
		return
	}
	if _, err = tx.ExecContext(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		unavailable(w)
		return
	}
	var revision int64
	var state string
	if err = tx.QueryRowContext(r.Context(), `SELECT revision,sale_state FROM tariffs WHERE id=$1 FOR UPDATE`, id).Scan(&revision, &state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httputil.RespondError(w, 404, "tariff_not_found")
		} else {
			unavailable(w)
		}
		return
	}
	if r.Method == http.MethodDelete {
		expected, convErr := strconv.ParseInt(strings.Trim(r.Header.Get("If-Match"), `"`), 10, 64)
		if convErr != nil || expected != revision {
			httputil.RespondError(w, 409, "tariff_revision_conflict")
			return
		}
		if state == "available" {
			httputil.RespondError(w, 409, "pause_tariff_before_delete")
			return
		}
		var referenced bool
		if err = tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM orders WHERE snapshot->>'tariff_id'=$1 OR snapshot->>'offer_id'=$1)`, id.String()).Scan(&referenced); err != nil {
			unavailable(w)
			return
		}
		if referenced {
			httputil.RespondError(w, 409, "tariff_has_historical_orders")
			return
		}
		if _, err = tx.ExecContext(r.Context(), `DELETE FROM tariffs WHERE id=$1`, id); err != nil {
			unavailable(w)
			return
		}
		if err = writeCanonicalAdminAudit(r.Context(), tx, "tariff_delete", map[string]any{"tariff_id": id.String()}); err != nil {
			unavailable(w)
			return
		}
		if err = tx.Commit(); err != nil {
			unavailable(w)
			return
		}
		httputil.RespondJSON(w, 200, map[string]bool{"success": true})
		return
	}
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT, DELETE")
		httputil.RespondError(w, 405, "method_not_allowed")
		return
	}
	var req canonicalAdminTariffDTO
	if decodeRuntimeJSONFromRequest(w, r, 16<<10, &req) != nil || validateCanonicalAdminTariff(req) != nil {
		httputil.RespondError(w, 400, "invalid_tariff")
		return
	}
	expected, convErr := strconv.ParseInt(req.ExpectedRevision, 10, 64)
	if convErr != nil || expected != revision {
		httputil.RespondError(w, 409, "tariff_revision_conflict")
		return
	}
	if !canonicalTariffSquadsMatch(r.Context(), tx, req.SquadUUIDs) {
		httputil.RespondError(w, 409, "tariff_squads_are_shared_product_policy")
		return
	}
	minor, extra := tariffMinor(req.Price), tariffMinor(req.ExtraDevicePrice)
	if minor < 1 || extra < 0 {
		httputil.RespondError(w, 400, "invalid_tariff_price")
		return
	}
	if req.IsActive && state != "available" {
		httputil.RespondError(w, 409, "paid_tariff_requires_guarded_publication")
		return
	}
	if state == "available" && !req.IsActive {
		state = "paused"
	}
	var oldMinor, oldDuration, oldDevices int64
	var oldRate []byte
	if err = tx.QueryRowContext(r.Context(), `SELECT base_price_minor,duration_days,included_devices,extra_seat_rate FROM tariffs WHERE id=$1`, id).Scan(&oldMinor, &oldDuration, &oldDevices, &oldRate); err != nil {
		unavailable(w)
		return
	}
	var oldTerms struct {
		Rate  int64 `json:"rate_minor"`
		Basis int64 `json:"basis_seconds"`
	}
	if json.Unmarshal(oldRate, &oldTerms) != nil {
		unavailable(w)
		return
	}
	financialChanged := oldMinor != minor || oldDuration != req.DurationDays || oldDevices != req.IncludedDevices || oldTerms.Rate != extra || oldTerms.Basis != req.DurationDays*86400
	var rateJSON []byte
	rateJSON, _ = json.Marshal(struct {
		Rate     int64  `json:"rate_minor"`
		Basis    int64  `json:"basis_seconds"`
		Minimum  int64  `json:"psp_minimum_minor"`
		Rounding string `json:"rounding_policy"`
	}{extra, req.DurationDays * 86400, 100, "half_up"})
	if _, err = tx.ExecContext(r.Context(), `UPDATE tariffs SET base_price_minor=$2,duration_days=$3,included_devices=$4,extra_seat_rate=$5,sale_state=$6,revision=revision+1 WHERE id=$1`, id, minor, req.DurationDays, req.IncludedDevices, string(rateJSON), state); err != nil {
		unavailable(w)
		return
	}
	if _, err = tx.ExecContext(r.Context(), `UPDATE tariff_editor_fields SET display_name=$2,description=$3,sort_order=$4 WHERE tariff_id=$1`, id, strings.TrimSpace(req.Name), strings.TrimSpace(req.Description), req.SortOrder); err != nil {
		unavailable(w)
		return
	}
	if state == "available" && financialChanged {
		if s.publisher == nil {
			httputil.RespondError(w, 503, "tariff_publication_validation_unavailable")
			return
		}
		if err = s.publisher.ValidateLiveOfferUpdate(r.Context(), tx, id.String()); err != nil {
			if errors.Is(err, v1candidate.ErrPaidPublication) || strings.Contains(err.Error(), "incompatible") || strings.Contains(err.Error(), "unavailable") {
				httputil.RespondError(w, 409, "active_tariff_terms_not_executable")
			} else {
				unavailable(w)
			}
			return
		}
	}
	if err = writeCanonicalAdminAudit(r.Context(), tx, "tariff_update", map[string]any{"tariff_id": id.String(), "revision": revision + 1, "sale_state": state}); err != nil {
		unavailable(w)
		return
	}
	if err = tx.Commit(); err != nil {
		unavailable(w)
		return
	}
	req.ID, req.Revision, req.SaleState = id.String(), strconv.FormatInt(revision+1, 10), state
	req.IsActive = state == "available"
	httputil.RespondJSON(w, 200, req)
}

func validateCanonicalAdminTariff(t canonicalAdminTariffDTO) error {
	if strings.TrimSpace(t.Name) == "" || len([]rune(strings.TrimSpace(t.Name))) > 100 || len([]rune(t.Description)) > 2000 || t.DurationDays < 1 || t.DurationDays > 3650 || t.IncludedDevices < 3 || t.IncludedDevices > 10 || t.SortOrder < 0 || t.SortOrder > 1000000 || !validCanonicalMoney(t.Price, true) || !validCanonicalMoney(t.ExtraDevicePrice, false) || len(t.SquadUUIDs) == 0 || len(t.SquadUUIDs) > 100 {
		return errors.New("invalid_tariff")
	}
	seen := map[string]bool{}
	for _, raw := range t.SquadUUIDs {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil || seen[id.String()] {
			return errors.New("invalid_squads")
		}
		seen[id.String()] = true
	}
	return nil
}

// The first tariff form is also the explicit owner choice of the shared ordinary
// Squad policy. Initialize it in the same transaction as the draft tariff so an
// empty catalogue can be bootstrapped without publishing or changing sales state.
func ensureCanonicalTariffPolicy(ctx context.Context, tx *sql.Tx, squads []string) (bool, error) {
	groups, err := json.Marshal(struct {
		Squads []string `json:"squad_uuids"`
	}{squads})
	if err != nil {
		return false, err
	}
	policyID := uuid.NewString()
	result, err := tx.ExecContext(ctx, `INSERT INTO product_policy(id,singleton,revision,included_devices,ordinary_policy)
VALUES($1,true,1,3,$2) ON CONFLICT(singleton) DO NOTHING`, policyID, string(groups))
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

func validCanonicalMoney(v float64, positive bool) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 90071992547409.91 || math.Abs(v*100-math.Round(v*100)) > 0.00001 {
		return false
	}
	return !positive || v > 0
}
func tariffMinor(v float64) int64 {
	if !validCanonicalMoney(v, false) {
		return -1
	}
	return int64(math.Round(v * 100))
}

func canonicalTariffSquadsMatch(ctx context.Context, tx *sql.Tx, input []string) bool {
	var raw []byte
	if tx.QueryRowContext(ctx, `SELECT ordinary_policy FROM product_policy WHERE singleton`).Scan(&raw) != nil {
		return false
	}
	var policy struct {
		Squads []string `json:"squad_uuids"`
	}
	if json.Unmarshal(raw, &policy) != nil || len(policy.Squads) != len(input) {
		return false
	}
	a, b := append([]string{}, policy.Squads...), append([]string{}, input...)
	for i := range a {
		ai, e1 := uuid.Parse(a[i])
		bi, e2 := uuid.Parse(b[i])
		if e1 != nil || e2 != nil {
			return false
		}
		a[i], b[i] = ai.String(), bi.String()
	}
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
		for j := i; j > 0 && b[j] < b[j-1]; j-- {
			b[j], b[j-1] = b[j-1], b[j]
		}
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
