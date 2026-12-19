package integration

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

type deviceStep struct {
	Op, HWID, Mode string
	Revision       int64
	Terms          DeviceTerms
	Want           string
	Occupied       int
}
type deviceCase struct {
	ID    string
	Terms DeviceTerms
	Steps []deviceStep
}
type merchantCase struct {
	ID              string
	Capabilities    MerchantCapabilities
	Amount          int64
	Reference, Want string
}
type writeStep struct {
	Op         string
	Attempt    Attempt
	Completion Completion
	Want       string
}
type writeCase struct {
	ID    string
	Steps []writeStep
}
type fixtures struct {
	Scope    string
	Devices  []deviceCase
	Merchant []merchantCase
	Writes   []writeCase
}

func loadFixtures(t *testing.T) fixtures {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../../../testdata/p006-contracts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixtures
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.Scope != "synthetic_only" || len(f.Devices) == 0 || len(f.Merchant) == 0 || len(f.Writes) == 0 {
		t.Fatal("missing/scope-invalid fixtures")
	}
	seen := map[string]bool{}
	for _, id := range func() []string {
		ids := []string{}
		for _, v := range f.Devices {
			ids = append(ids, v.ID)
		}
		for _, v := range f.Merchant {
			ids = append(ids, v.ID)
		}
		for _, v := range f.Writes {
			ids = append(ids, v.ID)
		}
		return ids
	}() {
		if id == "" || seen[id] {
			t.Fatal("duplicate/missing fixture ID")
		}
		seen[id] = true
	}
	return f
}
func TestDeviceContracts(t *testing.T) {
	for _, c := range loadFixtures(t).Devices {
		t.Run(c.ID, func(t *testing.T) {
			r := NewDeviceRegistry(c.Terms)
			for _, s := range c.Steps {
				if s.Op == "increase" {
					if got := r.Increase(s.Terms); got != s.Want {
						t.Fatalf("increase=%s want=%s", got, s.Want)
					}
					continue
				}
				if s.Op != "admit" {
					t.Fatal("unknown fixture operation")
				}
				got := r.Admit(s.HWID, s.Mode, s.Revision)
				if got.Code != s.Want || got.Occupied != s.Occupied {
					t.Fatalf("got %+v want %s/%d", got, s.Want, s.Occupied)
				}
			}
		})
	}
	if got := (NativeAdmissionGate{}).Check(); got != "native_capability_unverified" {
		t.Fatal(got)
	}
}
func TestDeviceConcurrentLastSlot(t *testing.T) {
	r := NewDeviceRegistry(DeviceTerms{Revision: 1, Cap: 3, Source: "fixture-paid-order"})
	for _, id := range []string{"one", "two"} {
		if r.Admit(id, "ordinary", 1).Code != "admitted" {
			t.Fatal("seed failed")
		}
	}
	start := make(chan struct{})
	results := make(chan DeviceDecision, 2)
	var wg sync.WaitGroup
	for _, id := range []string{"three", "four"} {
		wg.Add(1)
		go func(id string) { defer wg.Done(); <-start; results <- r.Admit(id, "bypass", 1) }(id)
	}
	close(start)
	wg.Wait()
	close(results)
	admitted, denied := 0, 0
	for d := range results {
		if d.Code == "admitted" {
			admitted++
		} else if d.Code == "cap_reached" {
			denied++
		} else {
			t.Fatal(d)
		}
	}
	if admitted != 1 || denied != 1 {
		t.Fatalf("admitted=%d denied=%d", admitted, denied)
	}
}
func TestMerchantContracts(t *testing.T) {
	for _, c := range loadFixtures(t).Merchant {
		t.Run(c.ID, func(t *testing.T) {
			if got := c.Capabilities.CheckLocalQuote(c.Amount, c.Reference); got != c.Want {
				t.Fatalf("got=%s want=%s", got, c.Want)
			}
			if c.Capabilities.CheckExternalCheckout() != "merchant_capability_unverified" {
				t.Fatal("fixture enabled live merchant")
			}
		})
	}
	for _, raw := range []string{`{"amount_minor":1.5}`, `{"amount_minor":9223372036854775808}`} {
		var p ExpectedPayment
		if json.Unmarshal([]byte(raw), &p) == nil {
			t.Fatal("noninteger/overflow accepted")
		}
	}
}
func TestMerchantFactScopeAndUnknown(t *testing.T) {
	expected := ExpectedPayment{Provider: "fixture", Merchant: "merchant-a", TransactionID: "tx-a", OrderRef: "order-a", OwnerRef: "owner-a", Currency: "RUB", AmountMinor: 101}
	for _, origin := range []string{"verified_status_fixture", "verified_webhook_fixture"} {
		fact := PaymentFact{ExpectedPayment: expected, Origin: origin, State: "paid"}
		if ClassifyPayment(expected, fact) != "matched_paid_fact" {
			t.Fatal("valid synthetic fact rejected")
		}
		for _, field := range []string{"provider", "merchant", "tx", "order", "owner", "currency", "amount"} {
			t.Run(origin+"/"+field, func(t *testing.T) {
				bad := fact
				switch field {
				case "provider":
					bad.Provider = "other"
				case "merchant":
					bad.Merchant = "other"
				case "tx":
					bad.TransactionID = "other"
				case "order":
					bad.OrderRef = "other"
				case "owner":
					bad.OwnerRef = "other"
				case "currency":
					bad.Currency = "USD"
				case "amount":
					bad.AmountMinor++
				}
				if ClassifyPayment(expected, bad) != "payment_mismatch" {
					t.Fatal("mismatch accepted")
				}
			})
		}
	}
	for state, want := range map[string]string{"pending": "pending", "unknown": "unknown_no_new_charge", "refund_confirmed": "matched_refund_fact", "unmapped": "status_unmapped"} {
		if got := ClassifyPayment(expected, PaymentFact{ExpectedPayment: expected, Origin: "verified_status_fixture", State: state}); got != want {
			t.Fatal(got, want)
		}
	}
	if got := ClassifyPayment(expected, PaymentFact{ExpectedPayment: expected, Origin: "browser", State: "paid"}); got != "authoritative_fact_required" {
		t.Fatal(got)
	}
	if RetryUnknownCreate() != "new_charge_forbidden_until_resolution" {
		t.Fatal("unsafe retry")
	}
}
func errorCode(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}
func TestRemoteWriteContracts(t *testing.T) {
	for _, c := range loadFixtures(t).Writes {
		t.Run(c.ID, func(t *testing.T) {
			j := NewMemoryJournal()
			for _, s := range c.Steps {
				var err error
				switch s.Op {
				case "begin":
					err = j.Begin(s.Attempt)
				case "unknown":
					err = j.Unknown(s.Attempt)
				case "complete":
					err = j.Complete(s.Completion)
				default:
					t.Fatal("unknown operation")
				}
				if got := errorCode(err); got != s.Want {
					t.Fatalf("%s got=%s want=%s", s.Op, got, s.Want)
				}
			}
		})
	}
	if ExternalWriteGate() != "remote_terminal_capability_unverified" {
		t.Fatal("fixture enabled live writes")
	}
}
func TestUnknownLeaseEpochAndOldEvents(t *testing.T) {
	j := NewMemoryJournal()
	a := Attempt{Identity: "old", ID: "a", Epoch: 1, Generation: 1, Desired: Desired{Active: true, Cap: 3}}
	if err := j.Begin(a); err != nil {
		t.Fatal(err)
	}
	if err := j.Unknown(a); err != nil {
		t.Fatal(err)
	}
	// Arbitrary lease expiry, another coordinator or a new epoch cannot clear unknown.
	for _, epoch := range []int64{1, 2, 100} {
		next := a
		next.ID = "next"
		next.Epoch = epoch
		next.Generation = 2
		if !errors.Is(j.Begin(next), ErrUnresolved) {
			t.Fatal("unknown bypass")
		}
	}
	b := Attempt{Identity: "new", ID: "b", Epoch: 2, Generation: 1, Desired: Desired{Active: false, Cap: 3}}
	if err := j.Begin(b); err != nil {
		t.Fatal(err)
	}
	if err := j.Complete(Completion{Attempt: b, Kind: "fixture_server_terminal", Reference: "fixture-proof", Observed: b.Desired}); err != nil {
		t.Fatal(err)
	}
	if FixtureRevokeComplete(j, []string{"old", "new"}) {
		t.Fatal("old unknown incorrectly revoked")
	}
	bad := Completion{Attempt: b, Kind: "fixture_server_terminal", Reference: "old-event", Observed: b.Desired}
	bad.Attempt.ID = a.ID
	if !errors.Is(j.Complete(bad), ErrStale) {
		t.Fatal("old identity event accepted")
	}
}

func TestLiveMerchantCapabilityRequiresAcceptedBoundsAndRecovery(t *testing.T) {
	c := MerchantCapabilities{Scope: "live_t004_t072", Provider: "platega", Merchant: "merchant", Currency: "RUB", MinimumMinor: IntCapability{Known: true, Value: 100}, MaximumMinor: IntCapability{Known: true, Value: 100000000}, ReferenceMaxBytes: IntCapability{Known: true, Value: 2048}, RegistryRecovery: true, ManualReviewMissingID: true}
	if c.CheckExternalCheckout() != "verified_external_checkout" || c.CheckLocalQuote(100, "signed-reference") != "payable_in_fixture" {
		t.Fatal("bounded merchant contract rejected")
	}
	for _, mutate := range []func(*MerchantCapabilities){func(x *MerchantCapabilities) { x.Scope = "synthetic" }, func(x *MerchantCapabilities) { x.RegistryRecovery = false }, func(x *MerchantCapabilities) { x.ManualReviewMissingID = false }, func(x *MerchantCapabilities) { x.ReferenceMaxBytes.Value = 2049 }, func(x *MerchantCapabilities) { x.MinimumMinor.Value = 99 }, func(x *MerchantCapabilities) { x.MaximumMinor.Value = 100000001 }} {
		x := c
		mutate(&x)
		if x.CheckExternalCheckout() != "merchant_capability_unverified" {
			t.Fatal("unverified merchant accepted")
		}
	}
}
