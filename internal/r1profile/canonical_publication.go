package r1profile

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/recovery"
)

// Publication checks owner authority and tariff terms. Quote, provider and
// provisioning readiness are checked at their execution boundaries.
type PublicationConfig struct {
	MinimumMinor *int64 `json:"minimum_minor"`
	TrialDevices *int64 `json:"trial_devices"`
}

type canonicalPublicationAuthority struct{}

func (a canonicalPublicationAuthority) AuthorizePublication(ctx context.Context, tx *sql.Tx, p actor.Principal, now time.Time) (v1candidate.PublicationSafety, error) {
	return v1candidate.PublicationSafety{}, (canonicalOwnerReadAuthority{}).AuthorizeSales(ctx, tx, p, now)
}

func (s *CanonicalIngress) publishCatalog(w http.ResponseWriter, r *http.Request) {
	var c struct {
		Offer      *v1candidate.CatalogPublicationCommand  `json:"offer,omitempty"`
		Discount   *v1candidate.DiscountPublicationCommand `json:"discount,omitempty"`
		Initialize *v1candidate.CatalogInitialization      `json:"initialize,omitempty"`
		Bypass     *v1candidate.BypassPublicationCommand   `json:"bypass,omitempty"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || recovery.ValidateJSONStructure(raw) != nil {
		http.Error(w, "invalid_publication", http.StatusBadRequest)
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || boolCount(c.Offer != nil, c.Discount != nil, c.Initialize != nil, c.Bypass != nil) != 1 {
		http.Error(w, "invalid_publication", http.StatusBadRequest)
		return
	}
	if s.publisher == nil {
		unavailable(w)
		return
	}
	if c.Initialize != nil {
		err = s.publisher.Initialize(r.Context(), *c.Initialize)
	} else if c.Bypass != nil {
		err = s.publisher.PublishBypass(r.Context(), *c.Bypass)
	} else if c.Offer != nil {
		err = s.publisher.Publish(r.Context(), *c.Offer)
	} else {
		err = s.publisher.DefineDiscount(r.Context(), *c.Discount)
	}
	if err != nil {
		if errors.Is(err, actor.ErrForbidden) {
			http.Error(w, "forbidden", http.StatusForbidden)
		} else {
			http.Error(w, "paid_offer_not_executable", http.StatusConflict)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func boolCount(values ...bool) int {
	n := 0
	for _, value := range values {
		if value {
			n++
		}
	}
	return n
}
