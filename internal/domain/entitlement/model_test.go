package entitlement

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"
)

type fixedClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fixedClock) Now() time.Time   { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *fixedClock) Set(at time.Time) { c.mu.Lock(); defer c.mu.Unlock(); c.at = utc(at) }

func instant(t *testing.T, value string) time.Time {
	t.Helper()
	if value == "" || value == "zero" {
		return time.Time{}
	}
	v, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatal(err)
	}
	return utc(v)
}

type moneyCase struct {
	ID       string       `json:"id"`
	Terms    ServerTariff `json:"terms"`
	Base     int64        `json:"base"`
	Quantity int64        `json:"quantity"`
	Seconds  int64        `json:"seconds"`
	Amount   int64        `json:"amount_minor"`
	Decision string       `json:"decision"`
	Error    string       `json:"error"`
}

type periodWant struct {
	Ref        string `json:"ref"`
	Start      string `json:"start"`
	End        string `json:"end"`
	Devices    *int64 `json:"devices"`
	Amount     *int64 `json:"amount_minor"`
	PaidAt     string `json:"paid_at"`
	ReceivedAt string `json:"received_at"`
	AppliedAt  string `json:"applied_at"`
}
type expected struct {
	Code          string       `json:"code"`
	Reason        string       `json:"reason"`
	Amount        *int64       `json:"amount_minor"`
	Start         string       `json:"start"`
	End           string       `json:"end"`
	Periods       *int         `json:"period_count"`
	Money         *int         `json:"money_count"`
	Addons        *int         `json:"addon_count"`
	Adjustments   *int         `json:"adjustment_count"`
	Compensations *int         `json:"compensation_count"`
	CapAt         string       `json:"cap_at"`
	Cap           *int64       `json:"cap"`
	Unchanged     bool         `json:"unchanged"`
	PeriodValues  []periodWant `json:"periods"`
}
type step struct {
	Op         string       `json:"op"`
	At         string       `json:"at"`
	ID         string       `json:"id"`
	Order      string       `json:"order"`
	Ref        string       `json:"ref"`
	Kind       string       `json:"kind"`
	Target     string       `json:"target"`
	Actor      string       `json:"actor"`
	Reason     string       `json:"reason"`
	Policy     string       `json:"policy_id"`
	Days       int64        `json:"days"`
	Devices    int64        `json:"devices"`
	Quantity   int64        `json:"quantity"`
	Seconds    int64        `json:"seconds"`
	Amount     int64        `json:"amount_minor"`
	PaidAt     string       `json:"paid_at"`
	ReceivedAt string       `json:"received_at"`
	ValidUntil string       `json:"valid_until"`
	Terms      ServerTariff `json:"terms"`
	Expect     expected     `json:"expect"`
}
type scenario struct {
	ID       string   `json:"id"`
	Criteria []string `json:"criteria"`
	Clock    string   `json:"clock"`
	Steps    []step   `json:"steps"`
}
type fixtures struct {
	Schema    int         `json:"schema_version"`
	Money     []moneyCase `json:"money_cases"`
	Scenarios []scenario  `json:"scenarios"`
}

func loadFixtures(t *testing.T) fixtures {
	t.Helper()
	raw, err := os.ReadFile("../../../testdata/t005-temporal-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixtures
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err = d.Decode(&f); err != nil {
		t.Fatal(err)
	}
	if f.Schema != 1 || len(f.Money) < 20 || len(f.Scenarios) < 20 {
		t.Fatal("incomplete fixture inventory")
	}
	seen := map[string]bool{}
	coverage := map[string]bool{}
	for _, c := range f.Scenarios {
		if c.ID == "" || seen[c.ID] || len(c.Steps) == 0 {
			t.Fatal("invalid/duplicate scenario", c.ID)
		}
		seen[c.ID] = true
		for _, id := range c.Criteria {
			coverage[id] = true
		}
	}
	for _, id := range []string{"AC-1", "AC-2", "AC-3", "AC-4", "AC-5", "AC-6", "AC-7", "BOUNDARY", "ROUNDING"} {
		if !coverage[id] {
			t.Fatal("missing criterion", id)
		}
	}
	return f
}

func digest(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func TestMoneyFixtures(t *testing.T) {
	f := loadFixtures(t)
	for _, c := range f.Money {
		t.Run(c.ID, func(t *testing.T) {
			terms, err := TermsFromServer(c.Terms)
			var result Calculation
			if err == nil {
				result, err = Amount(terms, c.Base, c.Quantity, c.Seconds)
			}
			if c.Error != "" {
				if err == nil || err.Error() != c.Error {
					t.Fatalf("got %v, want %s", err, c.Error)
				}
				t.Logf("CONTRACT_RESULT money/%s %s", c.ID, digest(c.Error))
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if result.AmountMinor != c.Amount || result.Decision != c.Decision {
				t.Fatalf("got %+v, want %d/%s", result, c.Amount, c.Decision)
			}
			if result.TermsHash != terms.Hash() {
				t.Fatal("lost immutable calculation provenance")
			}
			t.Logf("CONTRACT_RESULT money/%s %s", c.ID, digest(result))
		})
	}
}

func assertInvariants(t *testing.T, v View) {
	t.Helper()
	ordered := append([]Period(nil), v.Periods...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Start.Before(ordered[j].Start) })
	var previousEnd time.Time
	for _, p := range ordered {
		if p.Source.Ref == "" || p.Source.Actor == "" || p.Source.Reason == "" {
			t.Fatal("lost source provenance")
		}
		if p.End.Before(p.Start) || p.Devices < 3 {
			t.Fatal("invalid interval/cap")
		}
		if p.Start.Location() != time.UTC || p.End.Location() != time.UTC {
			t.Fatal("non-UTC interval")
		}
		if p.Start.Before(p.End) {
			if p.Start.Before(previousEnd) {
				t.Fatal("ordinary intervals overlap")
			}
			previousEnd = p.End
		}
		d, err := dayDuration(p.Days)
		if err != nil || p.AllocatedEnd.Sub(p.AllocatedStart) != d {
			t.Fatal("original duration/provenance lost")
		}
		if p.Source.Kind != "paid" {
			if p.Source.OrderID != "" || p.AmountMinor != 0 || p.Devices != 3 || !p.PaidAt.IsZero() || !p.ReceivedAt.IsZero() {
				t.Fatal("nonpaid source inherited paid revenue/slots")
			}
		} else {
			found := false
			for _, m := range v.Money {
				if m.OrderID == p.Source.OrderID && m.AmountMinor == p.AmountMinor && m.PaidAt.Equal(p.PaidAt) && m.ReceivedAt.Equal(p.ReceivedAt) {
					found = true
				}
			}
			if !found {
				t.Fatal("paid source has no matching immutable monetary fact")
			}
		}
	}
	for _, a := range v.Addons {
		found := false
		for _, p := range v.Periods {
			if p.Source.Key() == a.PeriodRef && p.Source.Kind == "paid" && !a.Start.Before(p.Start) && !a.End.After(p.End) && a.TermsHash == fingerprint(p.Terms) {
				found = true
			}
		}
		if !found || !a.Start.Before(a.End) || !a.Start.Equal(a.AppliedAt) || a.Quantity <= 0 {
			t.Fatal("addon leaked outside paid period")
		}
		found = false
		for _, m := range v.Money {
			if m.OrderID == a.OrderID && m.AmountMinor == a.AmountMinor && m.PaidAt.Equal(a.PaidAt) && m.ReceivedAt.Equal(a.ReceivedAt) {
				found = true
			}
		}
		if !found {
			t.Fatal("addon lost original payment provenance")
		}
	}
}

func runScenario(t *testing.T, c scenario) string {
	t.Helper()
	clock := &fixedClock{at: instant(t, c.Clock)}
	l, err := New("fixture-account", clock)
	if err != nil {
		t.Fatal(err)
	}
	quotes := map[string]Quote{}
	previews := map[string]Preview{}
	for index, s := range c.Steps {
		if s.At != "" {
			clock.Set(instant(t, s.At))
		}
		before := digest(l.View())
		r := Result{}
		payment := Payment{ID: s.ID, OrderID: s.Order, AccountID: "fixture-account", Currency: "RUB", AmountMinor: s.Amount, PaidAt: instant(t, s.PaidAt), ReceivedAt: instant(t, s.ReceivedAt), Verified: true}
		switch s.Op {
		case "paid":
			terms, e := TermsFromServer(s.Terms)
			if e != nil {
				t.Fatalf("fixture %s invalid server config: %v", c.ID, e)
			}
			r = l.GrantPaid(Source{Kind: "paid", Ref: s.Ref, OrderID: s.Order, Actor: s.Actor, Reason: s.Reason}, terms, s.Days, s.Devices, payment)
		case "nonpaid":
			r = l.GrantNonpaid(Source{Kind: s.Kind, Ref: s.Ref, OrderID: s.Order, Actor: s.Actor, Reason: s.Reason}, s.Policy, s.Days)
		case "activate":
			r = l.ConfirmActivation(s.Target)
		case "quote":
			q, e := l.QuoteAddon(s.Order, Selection{Quantity: s.Quantity}, instant(t, s.ValidUntil))
			if e != nil {
				r.Code = e.Error()
			} else {
				quotes[s.Ref] = q
				r = Result{Code: "quoted", Reason: q.Calculation().Decision, AmountMinor: q.Calculation().AmountMinor}
			}
		case "addon":
			q, exists := quotes[s.Ref]
			if !exists {
				t.Fatal("missing quote fixture", s.Ref)
			}
			r = l.ApplyAddon(q, payment)
		case "preview":
			p, e := l.PreviewShorten(s.ID, s.Target, s.Actor, s.Reason, s.Seconds)
			if e != nil {
				r.Code = e.Error()
			} else {
				previews[s.Ref] = p
				r = Result{Code: "previewed", End: p.NewEnd()}
			}
		case "adjust":
			p, exists := previews[s.Ref]
			if !exists {
				t.Fatal("missing preview fixture")
			}
			r = l.ApplyAdjustment(p)
		case "assert":
			r.Code = "observed"
		default:
			t.Fatal("unknown operation", s.Op)
		}
		w := s.Expect
		if w.Code != "" && r.Code != w.Code {
			t.Fatalf("%s step %d: code=%s/%s want %s/%s", c.ID, index, r.Code, r.Reason, w.Code, w.Reason)
		}
		if w.Reason != "" && r.Reason != w.Reason {
			t.Fatalf("%s step %d: reason=%s want %s", c.ID, index, r.Reason, w.Reason)
		}
		if w.Amount != nil && r.AmountMinor != *w.Amount {
			t.Fatalf("%s step %d: amount %d want %d", c.ID, index, r.AmountMinor, *w.Amount)
		}
		if w.Start != "" && !r.Start.Equal(instant(t, w.Start)) {
			t.Fatalf("%s step %d start %s want %s", c.ID, index, r.Start, w.Start)
		}
		if w.End != "" && !r.End.Equal(instant(t, w.End)) {
			t.Fatalf("%s step %d end %s want %s", c.ID, index, r.End, w.End)
		}
		v := l.View()
		assertInvariants(t, v)
		for _, pair := range []struct {
			want  *int
			got   int
			label string
		}{{w.Periods, len(v.Periods), "periods"}, {w.Money, len(v.Money), "money"}, {w.Addons, len(v.Addons), "addons"}, {w.Adjustments, len(v.Adjustments), "adjustments"}, {w.Compensations, len(v.Compensations), "compensations"}} {
			if pair.want != nil && pair.got != *pair.want {
				t.Fatalf("%s step %d: %s=%d want %d", c.ID, index, pair.label, pair.got, *pair.want)
			}
		}
		if w.Cap != nil && l.CapAt(instant(t, w.CapAt)) != *w.Cap {
			t.Fatalf("%s step %d cap mismatch", c.ID, index)
		}
		if w.Unchanged && digest(v) != before {
			t.Fatalf("%s step %d changed immutable/replayed state", c.ID, index)
		}
		for _, want := range w.PeriodValues {
			found := false
			for _, p := range v.Periods {
				if p.Source.Key() == want.Ref {
					found = true
					for _, value := range []struct {
						want string
						got  time.Time
					}{{want.Start, p.Start}, {want.End, p.End}, {want.PaidAt, p.PaidAt}, {want.ReceivedAt, p.ReceivedAt}, {want.AppliedAt, p.AppliedAt}} {
						if value.want != "" && !value.got.Equal(instant(t, value.want)) {
							t.Fatalf("%s step %d: period %s time %s want %s", c.ID, index, want.Ref, value.got, value.want)
						}
					}
					if want.Devices != nil && p.Devices != *want.Devices {
						t.Fatal("period device mismatch")
					}
					if want.Amount != nil && p.AmountMinor != *want.Amount {
						t.Fatal("period amount mismatch")
					}
				}
			}
			if !found {
				t.Fatal("expected source missing", want.Ref)
			}
		}
	}
	return digest(l.View())
}

func TestTemporalFixtures(t *testing.T) {
	f := loadFixtures(t)
	for _, c := range f.Scenarios {
		t.Run(c.ID, func(t *testing.T) { t.Logf("CONTRACT_RESULT temporal/%s %s", c.ID, runScenario(t, c)) })
	}
}

func TestRepeatDeterminism(t *testing.T) {
	for _, c := range loadFixtures(t).Scenarios {
		first := runScenario(t, c)
		for i := 0; i < 3; i++ {
			if runScenario(t, c) != first {
				t.Fatal("nondeterministic", c.ID)
			}
		}
	}
}

func TestImmutableServerPolicyAndClientBoundary(t *testing.T) {
	cfg := ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "ordinary", BaseMinor: 1000, SeatRateMinor: 101, RateBasisSeconds: 2 * DaySeconds, Rounding: "half_up", PSPMinimumMinor: 1}
	terms, err := TermsFromServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	originalHash := terms.Hash()
	cfg.Rounding = "floor"
	cfg.SeatRateMinor = 999
	copy := terms.Snapshot()
	copy.Rounding = "ceil"
	calc, err := Amount(terms, 0, 1, DaySeconds)
	if err != nil || calc.AmountMinor != 51 || terms.Hash() != originalHash {
		t.Fatal("server snapshot mutated")
	}
	for _, raw := range []string{`{"quantity":1,"rounding":"floor"}`, `{"quantity":1,"seat_rate_minor":0}`, `{"quantity":1,"terms":{"rounding":"ceil"}}`, `{"quantity":1} {"rounding":"floor"}`} {
		if _, err := DecodeSelection([]byte(raw)); err == nil {
			t.Fatal("client injected policy", raw)
		}
	}
	if s, err := DecodeSelection([]byte(`{"quantity":1}`)); err != nil || s.Quantity != 1 {
		t.Fatal("valid selection rejected")
	}
	if _, err := Amount(Terms{}, 0, 1, 1); err != PolicyRequired {
		t.Fatal("zero Terms used a default policy")
	}
	if _, err := Amount(Terms{}, -1, -1, -1); err != PolicyRequired {
		t.Fatal("missing policy was masked by another input error")
	}
}

func TestExactRoundingProperties(t *testing.T) {
	for _, mode := range []string{"half_up", "floor", "ceil"} {
		for rate := int64(0); rate < 10; rate++ {
			for qty := int64(0); qty < 5; qty++ {
				for secs := int64(0); secs < 6; secs++ {
					for basis := int64(1); basis < 7; basis++ {
						terms, err := TermsFromServer(ServerTariff{TariffID: "property", Revision: 1, PolicyID: "ordinary", SeatRateMinor: rate, RateBasisSeconds: basis, Rounding: mode})
						if err != nil {
							t.Fatal(err)
						}
						got, err := Amount(terms, 1, qty, secs)
						if err != nil {
							t.Fatal(err)
						}
						n := basis + rate*qty*secs
						want := n / basis
						if mode == "ceil" {
							want = (n + basis - 1) / basis
						}
						if mode == "half_up" {
							want = (2*n + basis) / (2 * basis)
						}
						if got.AmountMinor != want {
							t.Fatalf("rounding %s got %d want %d", mode, got.AmountMinor, want)
						}
					}
				}
			}
		}
	}
}

func TestClockOverflowAndReadCopies(t *testing.T) {
	clock := &fixedClock{at: instant(t, "2028-01-01T00:00:00Z")}
	l, _ := New("fixture-account", clock)
	if _, err := New("fixture-account", nil); err == nil {
		t.Fatal("hidden clock fallback")
	}
	if _, err := dayDuration(math.MaxInt64); err == nil {
		t.Fatal("duration overflow")
	}
	if _, err := addTime(instant(t, "9999-12-31T00:00:00Z"), 24*time.Hour); err == nil {
		t.Fatal("calendar overflow")
	}
	s := Source{Kind: "trial", Ref: "trial", Actor: "fixture-owner", Reason: "fixture"}
	if r := l.GrantNonpaid(s, "ordinary", 1); r.Code != "granted" {
		t.Fatal(r)
	}
	view := l.View()
	view.Periods[0].Devices = 999
	if l.CapAt(clock.Now()) != 3 {
		t.Fatal("read view mutated ledger")
	}
	preview, err := l.PreviewShorten("adjust", s.Key(), "owner", "fixture", DaySeconds)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := New("other-account", clock)
	other.GrantNonpaid(s, "ordinary", 1)
	before := digest(other.View())
	if r := other.ApplyAdjustment(preview); r.Code != "invalid_preview" || digest(other.View()) != before {
		t.Fatal("cross-account preview accepted", r)
	}
	terms, _ := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "ordinary", BaseMinor: 1000, SeatRateMinor: 100, RateBasisSeconds: DaySeconds, Rounding: "half_up"})
	p := Payment{ID: "unverified", OrderID: "unverified", AccountID: "fixture-account", Currency: "RUB", AmountMinor: 1000, PaidAt: clock.Now(), ReceivedAt: clock.Now()}
	before = digest(l.View())
	if r := l.GrantPaid(Source{Kind: "paid", Ref: "unverified", OrderID: p.OrderID, Actor: "server", Reason: "fixture"}, terms, 1, 3, p); r.Code != "authoritative_payment_required" || digest(l.View()) != before {
		t.Fatal("unverified payment accepted", r)
	}
	p.ID, p.OrderID, p.Verified = "verified", "verified", true
	if r := l.GrantPaid(Source{Kind: "paid", Ref: "verified", OrderID: p.OrderID, Actor: "server", Reason: "fixture"}, terms, 2, 3, p); r.Code != "granted" {
		t.Fatal(r)
	}
	clock.Set(clock.Now().Add(24 * time.Hour))
	q, err := l.QuoteAddon("immutable-quote", Selection{Quantity: 1}, clock.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	hash := q.Hash()
	copyTerms, copyCalc := q.Terms(), q.Calculation()
	copyTerms.Rounding, copyCalc.AmountMinor = "ceil", 0
	if q.Hash() != hash || q.OriginalCap() != 3 || q.Calculation().AmountMinor != 200 {
		t.Fatal("quote snapshot mutated")
	}
}

func TestConcurrentPaymentsAndReplay(t *testing.T) {
	clock := &fixedClock{at: instant(t, "2028-01-01T00:00:00Z")}
	l, _ := New("fixture-account", clock)
	terms, _ := TermsFromServer(ServerTariff{TariffID: "fixture", Revision: 1, PolicyID: "ordinary", BaseMinor: 1000, RateBasisSeconds: DaySeconds, Rounding: "floor"})
	start := make(chan struct{})
	out := make(chan Result, 8)
	var wg sync.WaitGroup
	for _, id := range []string{"A", "B"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			<-start
			p := Payment{ID: id, OrderID: "order-" + id, AccountID: "fixture-account", Currency: "RUB", AmountMinor: 1000, PaidAt: clock.Now(), ReceivedAt: clock.Now(), Verified: true}
			s := Source{Kind: "paid", Ref: id, OrderID: p.OrderID, Actor: "fixture-server", Reason: "verified fixture"}
			for n := 0; n < 4; n++ {
				out <- l.GrantPaid(s, terms, 10, 3, p)
			}
		}(id)
	}
	close(start)
	wg.Wait()
	close(out)
	counts := map[string]int{}
	for r := range out {
		counts[r.Code]++
	}
	if counts["granted"] != 2 || counts["replayed"] != 6 || len(counts) != 2 {
		t.Fatal("concurrent lost/duplicate grant", counts)
	}
	v := l.View()
	assertInvariants(t, v)
	if len(v.Periods) != 2 || len(v.Money) != 2 || !l.tail(clock.Now()).Equal(clock.Now().Add(20*24*time.Hour)) {
		t.Fatal("lost concurrent source duration")
	}
	// Both lock-acquisition orders are legal; exact per-source bounds are tested
	// separately for A->B and B->A fixtures, not claimed to be commutative.
	if v.Periods[0].Source.Ref != "A" || v.Periods[1].Source.Ref != "B" {
		t.Fatal("lost provenance")
	}
	t.Run("paid-and-bonus", func(t *testing.T) {
		ledger, _ := New("fixture-account", clock)
		barrier := make(chan struct{})
		results := make(chan Result, 8)
		var workers sync.WaitGroup
		workers.Add(2)
		go func() {
			defer workers.Done()
			<-barrier
			p := Payment{ID: "paid", OrderID: "order", AccountID: "fixture-account", Currency: "RUB", AmountMinor: 1000, PaidAt: clock.Now(), ReceivedAt: clock.Now(), Verified: true}
			for i := 0; i < 4; i++ {
				results <- ledger.GrantPaid(Source{Kind: "paid", Ref: "paid", OrderID: "order", Actor: "server", Reason: "fixture"}, terms, 10, 3, p)
			}
		}()
		go func() {
			defer workers.Done()
			<-barrier
			for i := 0; i < 4; i++ {
				results <- ledger.GrantNonpaid(Source{Kind: "operator", Ref: "bonus", Actor: "owner", Reason: "fixture"}, "ordinary", 3)
			}
		}()
		close(barrier)
		workers.Wait()
		close(results)
		counts := map[string]int{}
		for r := range results {
			counts[r.Code]++
		}
		if counts["granted"] != 2 || counts["replayed"] != 6 || len(counts) != 2 {
			t.Fatal(counts)
		}
		view := ledger.View()
		assertInvariants(t, view)
		if len(view.Money) != 1 || len(view.Periods) != 2 || !ledger.tail(clock.Now()).Equal(clock.Now().Add(13*24*time.Hour)) {
			t.Fatal("lost concurrent paid/nonpaid source")
		}
	})
}

func TestNoInfrastructureOrWallClockInModel(t *testing.T) {
	for _, name := range []string{"../billing/money.go", "model.go", "hydrate.go", "renewal.go", "saved_addon.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range f.Imports {
			for _, forbidden := range []string{"database/", "net", "remnawave-fusion/internal/"} {
				if strings.HasPrefix(strings.Trim(i.Path.Value, `"`), forbidden) && strings.Trim(i.Path.Value, `"`) != "remnawave-fusion/internal/domain/billing" {
					t.Fatal("infrastructure dependency", name, i.Path.Value)
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if x, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := x.X.(*ast.Ident); ok && id.Name == "time" && (x.Sel.Name == "Now" || x.Sel.Name == "Local") {
					t.Fatal("wall clock dependency")
				}
			}
			if x, ok := n.(*ast.BasicLit); ok && x.Kind == token.FLOAT {
				t.Fatal("floating point literal")
			}
			if x, ok := n.(*ast.Ident); ok && (x.Name == "float32" || x.Name == "float64") {
				t.Fatal("floating point money")
			}
			return true
		})
	}
}
