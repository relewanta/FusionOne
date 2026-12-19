package r1profile

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
)

type canonicalPromoTerms struct {
	TariffIDs []string              `json:"tariff_ids"`
	DayPolicy *catalog.ServerPolicy `json:"day_policy,omitempty"`
}
type canonicalPromoDTO struct {
	Code             string   `json:"code"`
	Type             string   `json:"type"`
	Value            int64    `json:"val"`
	Uses             int64    `json:"uses"`
	ExpirationDays   int64    `json:"exp_days"`
	OnlyNew          bool     `json:"only_new"`
	AllTariffs       bool     `json:"all_tariffs"`
	TariffIDs        []string `json:"tariff_ids"`
	ExpectedRevision int64    `json:"expected_revision"`
}
type canonicalPromoView struct {
	Code        string     `json:"code"`
	PromoType   string     `json:"promo_type"`
	RewardValue int64      `json:"reward_value"`
	CurrentUses int64      `json:"current_uses"`
	MaxUses     int64      `json:"max_uses"`
	ExpiresAt   *time.Time `json:"expires_at"`
	OnlyNew     bool       `json:"only_new"`
	IsActive    bool       `json:"is_active"`
	TariffIDs   []string   `json:"tariff_ids"`
	Revision    int64      `json:"revision"`
}

func (s *CanonicalIngress) adminPromos(w http.ResponseWriter, r *http.Request) {
	db := s.security.DB()
	switch r.Method {
	case http.MethodGet:
		status := r.URL.Query().Get("status")
		if status == "" {
			status = "active"
		}
		if status != "active" && status != "expired" && status != "all" {
			httputil.RespondError(w, 400, "invalid_status")
			return
		}
		rows, err := db.QueryContext(r.Context(), `SELECT code,kind,reward,current_uses,max_uses,expires_at,only_new,disabled_at,terms,revision FROM promo_definitions WHERE $1='all' OR ($1='active' AND disabled_at IS NULL AND current_uses<max_uses AND (expires_at IS NULL OR expires_at>clock_timestamp())) OR ($1='expired' AND (disabled_at IS NOT NULL OR current_uses>=max_uses OR (expires_at IS NOT NULL AND expires_at<=clock_timestamp()))) ORDER BY code`, status)
		if err != nil {
			unavailable(w)
			return
		}
		defer rows.Close()
		out := make([]canonicalPromoView, 0)
		for rows.Next() {
			var v canonicalPromoView
			var disabled sql.NullTime
			var raw []byte
			if err = rows.Scan(&v.Code, &v.PromoType, &v.RewardValue, &v.CurrentUses, &v.MaxUses, &v.ExpiresAt, &v.OnlyNew, &disabled, &raw, &v.Revision); err != nil {
				unavailable(w)
				return
			}
			var terms canonicalPromoTerms
			if json.Unmarshal(raw, &terms) != nil {
				unavailable(w)
				return
			}
			v.TariffIDs = terms.TariffIDs
			v.IsActive = !disabled.Valid && v.CurrentUses < v.MaxUses && (v.ExpiresAt == nil || v.ExpiresAt.After(time.Now()))
			out = append(out, v)
		}
		if rows.Err() != nil {
			unavailable(w)
			return
		}
		httputil.RespondJSON(w, 200, out)
	case http.MethodPost:
		var req canonicalPromoDTO
		if decodePromo(w, r, &req) != nil {
			httputil.RespondError(w, 400, "invalid_promo")
			return
		}
		req.Code = strings.ToUpper(strings.TrimSpace(req.Code))
		if !validPromoInput(req) {
			httputil.RespondError(w, 400, "invalid_promo")
			return
		}
		terms, err := s.promoTerms(r.Context(), req)
		if err != nil {
			httputil.RespondError(w, 409, "promo_configuration_unavailable")
			return
		}
		raw, _ := json.Marshal(terms)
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
		var result sql.Result
		result, err = tx.ExecContext(r.Context(), `INSERT INTO promo_definitions(code,kind,reward,max_uses,current_uses,only_new,expires_at,grant_valid_until,terms,revision,disabled_at) VALUES($1,$2,$3,$4,0,$5,clock_timestamp()+$6::bigint*interval '1 day',NULL,$7,1,NULL) ON CONFLICT DO NOTHING`, req.Code, req.Type, req.Value, req.Uses, req.OnlyNew, req.ExpirationDays, string(raw))
		if err != nil {
			promoAdminError(w, err)
			return
		}
		n, _ := result.RowsAffected()
		if n != 1 {
			httputil.RespondError(w, 409, "promo_code_exists")
			return
		}
		if err = writeCanonicalAdminAudit(r.Context(), tx, "promocode_create", map[string]any{"code": req.Code, "kind": req.Type, "max_uses": req.Uses}); err != nil {
			unavailable(w)
			return
		}
		if err = tx.Commit(); err != nil {
			unavailable(w)
			return
		}
		httputil.RespondJSON(w, 200, map[string]any{"code": req.Code})
	case http.MethodPut:
		var req canonicalPromoDTO
		if decodePromo(w, r, &req) != nil {
			httputil.RespondError(w, 400, "invalid_promo")
			return
		}
		req.Code = strings.ToUpper(strings.TrimSpace(req.Code))
		if !validCatalogCode(req.Code) || req.ExpectedRevision <= 0 || (!req.AllTariffs && len(req.TariffIDs) == 0) {
			httputil.RespondError(w, 400, "invalid_promo")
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
		var kind string
		var revision int64
		var raw []byte
		err = tx.QueryRowContext(r.Context(), `SELECT kind,revision,terms FROM promo_definitions WHERE code=$1 FOR UPDATE`, req.Code).Scan(&kind, &revision, &raw)
		if err != nil {
			promoAdminError(w, err)
			return
		}
		if kind != "discount" || revision != req.ExpectedRevision {
			httputil.RespondError(w, 409, "promo_revision_conflict")
			return
		}
		terms := canonicalPromoTerms{}
		if json.Unmarshal(raw, &terms) != nil {
			unavailable(w)
			return
		}
		if req.AllTariffs {
			terms.TariffIDs = []string{}
		} else {
			terms.TariffIDs = req.TariffIDs
		}
		for _, id := range terms.TariffIDs {
			var exists bool
			if err = tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM tariffs WHERE id=$1 AND sale_state='available')`, id).Scan(&exists); err != nil || !exists {
				httputil.RespondError(w, 400, "invalid_tariff_scope")
				return
			}
		}
		raw, _ = json.Marshal(terms)
		res, err := tx.ExecContext(r.Context(), `UPDATE promo_definitions SET terms=$2,revision=revision+1 WHERE code=$1 AND revision=$3 AND disabled_at IS NULL`, req.Code, string(raw), revision)
		if err != nil {
			promoAdminError(w, err)
			return
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			httputil.RespondError(w, 409, "promo_revision_conflict")
			return
		}
		if err = writeCanonicalAdminAudit(r.Context(), tx, "promocode_scope", map[string]any{"code": req.Code, "tariff_count": len(terms.TariffIDs)}); err != nil {
			unavailable(w)
			return
		}
		if err = tx.Commit(); err != nil {
			unavailable(w)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
		rev, parseErr := strconv.ParseInt(strings.Trim(r.Header.Get("If-Match"), `"`), 10, 64)
		if !validCatalogCode(code) || parseErr != nil || rev <= 0 {
			httputil.RespondError(w, 400, "invalid_promo_revision")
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
		res, err := tx.ExecContext(r.Context(), `UPDATE promo_definitions SET disabled_at=clock_timestamp(),revision=revision+1 WHERE code=$1 AND revision=$2 AND disabled_at IS NULL`, code, rev)
		if err != nil {
			promoAdminError(w, err)
			return
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			httputil.RespondError(w, 409, "promo_revision_conflict")
			return
		}
		if err = writeCanonicalAdminAudit(r.Context(), tx, "promocode_disable", map[string]any{"code": code}); err != nil {
			unavailable(w)
			return
		}
		if err = tx.Commit(); err != nil {
			unavailable(w)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		httputil.RespondError(w, 405, "method_not_allowed")
	}
}

func (s *CanonicalIngress) adminTariffsRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.adminTariffMutation(w, r)
		return
	}
	rows, err := s.security.DB().QueryContext(r.Context(), `SELECT t.id::text,e.display_name,e.description,t.duration_days,t.base_price_minor,t.sale_state,t.revision,t.included_devices,t.extra_seat_rate,e.sort_order,p.ordinary_policy FROM tariffs t JOIN tariff_editor_fields e ON e.tariff_id=t.id JOIN product_policy p ON p.id=t.policy_id ORDER BY e.sort_order,t.duration_days,t.id`)
	if err != nil {
		unavailable(w)
		return
	}
	defer rows.Close()
	type tariff struct {
		ID               string   `json:"id"`
		Name             string   `json:"name"`
		Description      string   `json:"description"`
		DurationDays     int64    `json:"duration_days"`
		Price            float64  `json:"price"`
		IncludedDevices  int64    `json:"included_devices"`
		ExtraDevicePrice float64  `json:"extra_device_price"`
		SortOrder        int64    `json:"sort_order"`
		SquadUUIDs       []string `json:"squad_uuids"`
		IsActive         bool     `json:"is_active"`
		SaleState        string   `json:"sale_state"`
		Revision         string   `json:"revision"`
	}
	out := make([]tariff, 0)
	for rows.Next() {
		var v tariff
		var minor, revision, rateMinor, basisSeconds int64
		var rate, policy []byte
		if err = rows.Scan(&v.ID, &v.Name, &v.Description, &v.DurationDays, &minor, &v.SaleState, &revision, &v.IncludedDevices, &rate, &v.SortOrder, &policy); err != nil {
			unavailable(w)
			return
		}
		var rateTerms struct {
			Rate  *int64 `json:"rate_minor"`
			Basis *int64 `json:"basis_seconds"`
		}
		var policyTerms struct {
			Squads []string `json:"squad_uuids"`
		}
		if json.Unmarshal(rate, &rateTerms) != nil || rateTerms.Rate == nil || rateTerms.Basis == nil || *rateTerms.Basis <= 0 || json.Unmarshal(policy, &policyTerms) != nil {
			unavailable(w)
			return
		}
		rateMinor, basisSeconds = *rateTerms.Rate, *rateTerms.Basis
		v.Price = float64(minor) / 100
		// Project the canonical per-second seat rate into the current editor's
		// full-term display amount using integer half-up arithmetic.
		n := new(big.Int).Mul(big.NewInt(rateMinor), big.NewInt(v.DurationDays*86400))
		d := big.NewInt(basisSeconds)
		n.Add(n, new(big.Int).Rsh(new(big.Int).Set(d), 1))
		n.Quo(n, d)
		v.ExtraDevicePrice = float64(n.Int64()) / 100
		v.SquadUUIDs = policyTerms.Squads
		v.IsActive = v.SaleState == "available"
		v.Revision = strconv.FormatInt(revision, 10)
		out = append(out, v)
	}
	if rows.Err() != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, 200, out)
}

func (s *CanonicalIngress) promoTerms(ctx context.Context, req canonicalPromoDTO) (canonicalPromoTerms, error) {
	t := canonicalPromoTerms{TariffIDs: []string{}}
	if req.Type == "discount" {
		if !req.AllTariffs {
			if len(req.TariffIDs) == 0 {
				return t, errors.New("tariff_scope_required")
			}
			for _, id := range req.TariffIDs {
				var exists bool
				if err := s.security.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tariffs WHERE id=$1 AND sale_state='available')`, id).Scan(&exists); err != nil || !exists {
					return t, errors.New("invalid_tariff_scope")
				}
			}
			t.TariffIDs = req.TariffIDs
		}
		return t, nil
	}
	var p catalog.ServerPolicy
	var raw []byte
	if err := s.security.DB().QueryRowContext(ctx, `SELECT id::text,revision,included_devices,ordinary_policy FROM product_policy WHERE singleton`).Scan(&p.ID, &p.Revision, &p.IncludedDevices, &raw); err != nil {
		return t, err
	}
	var groups struct {
		SquadUUIDs []string `json:"squad_uuids"`
	}
	if json.Unmarshal(raw, &groups) != nil {
		return t, errors.New("invalid_policy")
	}
	p.SquadUUIDs = groups.SquadUUIDs
	if _, err := catalog.NewPolicy(p); err != nil {
		return t, err
	}
	t.DayPolicy = &p
	return t, nil
}
func validCatalogCode(s string) bool {
	if len(s) < 3 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
func validPromoInput(r canonicalPromoDTO) bool {
	return validCatalogCode(r.Code) && (r.Type == "days" && r.Value >= 1 && r.Value <= 3650 || r.Type == "discount" && r.Value >= 1 && r.Value <= 99) && r.Uses >= 1 && r.Uses <= 1_000_000 && r.ExpirationDays >= 1 && r.ExpirationDays <= 3650 && (r.Type != "discount" || r.AllTariffs || len(r.TariffIDs) > 0)
}
func decodePromo(w http.ResponseWriter, r *http.Request, out *canonicalPromoDTO) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("trailing_json")
	}
	return nil
}
func authorizeCanonicalOwner(ctx context.Context, tx *sql.Tx) error {
	return repository.AuthorizeOwnerTransaction(ctx, tx)
}
func writeCanonicalAdminAudit(ctx context.Context, tx *sql.Tx, action string, detail any) error {
	p := actor.FromContext(ctx)
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES(gen_random_uuid(),$1,'admin_marketing',$2,$3,clock_timestamp())`, `admin:`+p.ID, action, string(raw))
	return err
}
func promoAdminError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		httputil.RespondError(w, 404, "promo_not_found")
		return
	}
	httputil.RespondError(w, 409, "promo_operation_failed")
}
