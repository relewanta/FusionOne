package v1candidate

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"remnawave-fusion/internal/domain/catalog"
)

// CatalogReader targets ONLY the verified provisional R1 schema. It does not
// install/upgrade a legacy DB or wire legacy checkout into the candidate model.
type CatalogReader struct{ db *sql.DB }

func NewCatalogReader(ctx context.Context, db *sql.DB) (*CatalogReader, error) {
	if e := Verify(ctx, db, Fingerprint()); e != nil {
		return nil, e
	}
	return &CatalogReader{db}, nil
}

const catalogSelect = `SELECT t.id,t.policy_id,p.id,p.revision,p.included_devices,p.ordinary_policy,t.duration_days,t.base_price_minor,t.included_devices,t.extra_seat_rate,t.currency,t.sale_state,t.revision FROM tariffs t JOIN product_policy p ON p.id=t.policy_id AND p.singleton=TRUE`

type catalogScanner interface{ Scan(...any) error }

func strictCatalogJSON(raw []byte, value any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(value); e != nil {
		return catalog.ErrInvalid
	}
	if e := d.Decode(new(any)); !errors.Is(e, io.EOF) {
		return catalog.ErrInvalid
	}
	return nil
}
func readCatalogOffer(row catalogScanner) (catalog.Offer, error) {
	var o catalog.ServerOffer
	var p catalog.ServerPolicy
	var policy, rate []byte
	e := row.Scan(&o.ID, &o.PolicyID, &p.ID, &p.Revision, &p.IncludedDevices, &policy, &o.DurationDays, &o.BaseMinor, &o.IncludedDevices, &rate, &o.Currency, &o.SaleState, &o.Revision)
	if e != nil {
		return catalog.Offer{}, e
	}
	if o.SaleState != "available" {
		return catalog.Offer{}, catalog.ErrUnavailable
	}
	var groups struct {
		Squads []string `json:"squad_uuids"`
	}
	if e = strictCatalogJSON(policy, &groups); e != nil {
		return catalog.Offer{}, e
	}
	p.SquadUUIDs = groups.Squads
	// Presence matters: an explicit trusted zero price/minimum is different from
	// an absent configuration. There is no production rounding default.
	var terms struct {
		Rate     *int64 `json:"rate_minor"`
		Basis    *int64 `json:"basis_seconds"`
		Minimum  *int64 `json:"psp_minimum_minor"`
		Rounding string `json:"rounding_policy"`
	}
	if e = strictCatalogJSON(rate, &terms); e != nil {
		return catalog.Offer{}, e
	}
	if terms.Rate == nil || terms.Basis == nil || terms.Minimum == nil {
		return catalog.Offer{}, catalog.ErrInvalid
	}
	o.SeatRateMinor = *terms.Rate
	o.RateBasisSeconds = *terms.Basis
	o.PSPMinimumMinor = *terms.Minimum
	o.Rounding = terms.Rounding
	common, e := catalog.NewPolicy(p)
	if e != nil {
		return catalog.Offer{}, e
	}
	return catalog.NewOffer(common, o)
}
func (r *CatalogReader) Available(ctx context.Context) ([]catalog.OwnedTerms, error) {
	rows, e := r.db.QueryContext(ctx, catalogSelect+` JOIN tariff_editor_fields e ON e.tariff_id=t.id WHERE t.sale_state='available' ORDER BY e.sort_order,t.duration_days,t.id`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []catalog.OwnedTerms{}
	for rows.Next() {
		o, e := readCatalogOffer(rows)
		if e != nil {
			return nil, e
		}
		t, e := o.Select()
		if e != nil {
			return nil, e
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func validCatalogID(s string) bool {
	v, e := uuid.Parse(s)
	return e == nil && v != uuid.Nil && v.String() == s
}
func (r *CatalogReader) Select(ctx context.Context, id string) (catalog.OwnedTerms, error) {
	if !validCatalogID(id) {
		return catalog.OwnedTerms{}, catalog.ErrInvalid
	}
	o, e := readCatalogOffer(r.db.QueryRowContext(ctx, catalogSelect+` WHERE t.id=$1`, id))
	if errors.Is(e, sql.ErrNoRows) {
		e = catalog.ErrUnavailable
	}
	if e != nil {
		return catalog.OwnedTerms{}, e
	}
	return o.Select()
}
func (r *CatalogReader) TermsForOrder(ctx context.Context, orderID, ownerID string) (catalog.OwnedTerms, error) {
	if !validCatalogID(orderID) || !validCatalogID(ownerID) {
		return catalog.OwnedTerms{}, catalog.ErrInvalid
	}
	var raw []byte
	var digest string
	e := r.db.QueryRowContext(ctx, `SELECT snapshot,snapshot_hash FROM orders WHERE id=$1 AND user_id=$2`, orderID, ownerID).Scan(&raw, &digest)
	if errors.Is(e, sql.ErrNoRows) {
		return catalog.OwnedTerms{}, catalog.ErrUnavailable
	}
	if e != nil {
		return catalog.OwnedTerms{}, e
	}
	var snapshot catalog.Snapshot
	if e = strictCatalogJSON(raw, &snapshot); e != nil {
		return catalog.OwnedTerms{}, e
	}
	return catalog.RestoreOwned(snapshot, digest)
}
