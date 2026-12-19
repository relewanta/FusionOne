package catalog

import (
	"encoding/json"
	"errors"
	"os"
	"remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/domain/billing"
	"testing"
)

func fixture(t *testing.T) (ServerPolicy, []ServerOffer) {
	t.Helper()
	raw, e := os.ReadFile("../../../testdata/t019-catalog.json")
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		Scope  string        `json:"scope"`
		Policy ServerPolicy  `json:"policy"`
		Offers []ServerOffer `json:"offers"`
	}
	if e = json.Unmarshal(raw, &f); e != nil || f.Scope == "" || len(f.Offers) != 3 {
		t.Fatal("invalid catalog fixture", e)
	}
	return f.Policy, f.Offers
}
func TestCatalogCommonRightsAndExactTerms(t *testing.T) {
	config, offers := fixture(t)
	policy, e := NewPolicy(config)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range offers {
		offer, e := NewOffer(policy, v)
		if e != nil {
			t.Fatal(e)
		}
		terms, e := offer.Select()
		if e != nil {
			t.Fatal(e)
		}
		s := terms.Snapshot()
		if s.Policy.IncludedDevices != 3 || s.PolicyHash != policy.Hash() || s.BaseMinor != v.BaseMinor || s.SeatRateMinor != v.SeatRateMinor || s.DurationDays != v.DurationDays || s.Rounding != v.Rounding {
			t.Fatal("offer rights or exact pricing drift")
		}
		money, e := terms.BillingTerms()
		if e != nil {
			t.Fatal(e)
		}
		if money.Snapshot().PolicyID != policy.Hash() || money.Snapshot().Rounding != v.Rounding {
			t.Fatal("money snapshot did not bind trusted policy")
		}
	}
}
func TestCatalogSnapshotsDetachedAndRestorable(t *testing.T) {
	config, offers := fixture(t)
	p, e := NewPolicy(config)
	if e != nil {
		t.Fatal(e)
	}
	offer, e := NewOffer(p, offers[0])
	if e != nil {
		t.Fatal(e)
	}
	owned, _ := offer.Select()
	digest := owned.Hash()
	config.SquadUUIDs[0] = offers[0].ID
	view := p.Snapshot()
	view.SquadUUIDs[0] = offers[1].ID
	snap := owned.Snapshot()
	snap.Policy.SquadUUIDs[0] = offers[1].ID
	if p.Hash() != owned.Snapshot().PolicyHash || owned.Hash() != digest {
		t.Fatal("shared mutable snapshot")
	}
	restored, e := RestoreOwned(owned.Snapshot(), digest)
	if e != nil || restored.Hash() != digest {
		t.Fatal("old owned terms not restorable", e)
	}
	snap = owned.Snapshot()
	snap.BaseMinor++
	if _, e = RestoreOwned(snap, digest); !errors.Is(e, ErrIncompatible) {
		t.Fatal("altered terms accepted", e)
	}
	snap = owned.Snapshot()
	snap.Policy.IncludedDevices = 4
	if _, e = RestoreOwned(snap, digest); e == nil {
		t.Fatal("four-seat snapshot accepted")
	}
}
func TestCatalogSaleStateAndInvalidConfiguration(t *testing.T) {
	config, offers := fixture(t)
	p, e := NewPolicy(config)
	if e != nil {
		t.Fatal(e)
	}
	for _, state := range []string{"draft", "paused", "retired"} {
		v := offers[0]
		v.SaleState = state
		o, e := NewOffer(p, v)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = o.Select(); !errors.Is(e, ErrUnavailable) {
			t.Fatal("unpublished offer selectable", state, e)
		}
	}
	invalid := []func(*ServerOffer){func(v *ServerOffer) { v.IncludedDevices = 0 }, func(v *ServerOffer) { v.IncludedDevices = 2 }, func(v *ServerOffer) { v.IncludedDevices = 11 }, func(v *ServerOffer) { v.PolicyID = offers[0].ID }, func(v *ServerOffer) { v.Currency = "USD" }, func(v *ServerOffer) { v.BaseMinor = 0 }, func(v *ServerOffer) { v.BaseMinor = order.MaxSafeMinor + 1 }, func(v *ServerOffer) { v.SeatRateMinor = -1 }, func(v *ServerOffer) { v.RateBasisSeconds = 0 }, func(v *ServerOffer) { v.SaleState = "unknown" }, func(v *ServerOffer) { v.DurationDays = 0 }}
	for _, change := range invalid {
		v := offers[0]
		change(&v)
		if _, e = NewOffer(p, v); e == nil {
			t.Fatal("invalid catalog configuration accepted")
		}
	}
	v := offers[0]
	v.IncludedDevices = 5
	independent, e := NewOffer(p, v)
	if e != nil {
		t.Fatal("offer-specific device limit rejected", e)
	}
	owned, _ := independent.Select()
	if owned.IncludedDevices() != 5 || owned.Snapshot().Policy.IncludedDevices != 3 {
		t.Fatal("tariff device limit changed shared policy")
	}
	legacy := owned.Snapshot()
	legacy.IncludedDevices = 0
	legacyHash := hash(legacy)
	restoredLegacy, e := RestoreOwned(legacy, legacyHash)
	if e != nil || restoredLegacy.IncludedDevices() != 3 || restoredLegacy.Hash() != legacyHash {
		t.Fatal("legacy three-device order snapshot did not restore", e)
	}
	v = offers[0]
	v.Rounding = ""
	if _, e = NewOffer(p, v); !errors.Is(e, billing.PolicyRequired) {
		t.Fatal("missing rounding was defaulted", e)
	}
	v = offers[0]
	v.BaseMinor = order.MaxSafeMinor
	o, e := NewOffer(p, v)
	if e != nil {
		t.Fatal(e)
	}
	terms, _ := o.Select()
	if terms.Snapshot().BaseMinor != order.MaxSafeMinor {
		t.Fatal("exact integer lost")
	}
	bad := config
	bad.SquadUUIDs = []string{config.SquadUUIDs[0], config.SquadUUIDs[0]}
	if _, e = NewPolicy(bad); e == nil {
		t.Fatal("duplicate groups accepted")
	}
	bad = config
	bad.IncludedDevices = 2
	if _, e = NewPolicy(bad); e == nil {
		t.Fatal("non-three common policy accepted")
	}
}
