package v1candidate

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/google/uuid"
	"net/http"
	"strings"
	"time"
)

// StockQuotaSource authenticates this process's exact authenticated Panel
// observations under the explicit T092 waiver. A disabled snapshot is an
// operational boundary, NOT terminal ACK, final Node usage or quiescence proof.
// The default authority contract and strict deployments remain unchanged.
type StockQuotaSource struct {
	read QuotaCounterReader
	key  [32]byte
}

func NewStockQuotaSource(origin string, client *http.Client, token QuotaReadToken, binding QuotaHTTPBinding, now func() time.Time, risk string) (*StockQuotaSource, error) {
	if risk != StockObservationKind {
		return nil, ErrCounterProof
	}
	read, err := NewRemnawaveQuotaReader(origin, client, token, binding, now)
	if err != nil {
		return nil, err
	}
	s := &StockQuotaSource{read: read}
	if _, err = rand.Read(s.key[:]); err != nil {
		return nil, ErrCounterProof
	}
	return s, nil
}
func (*StockQuotaSource) String() string {
	return "[private stock counter observations; accepted risk, no terminal ACK]"
}
func (s *StockQuotaSource) GoString() string { return s.String() }
func (s *StockQuotaSource) sign(v QuotaObservation) string {
	raw, _ := json.Marshal(v)
	h := hmac.New(sha256.New, s.key[:])
	_, _ = h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}
func (s *StockQuotaSource) Read(ctx context.Context, target QuotaReadTarget) (QuotaObservation, error) {
	v, err := s.read(ctx, target)
	if err != nil {
		return QuotaObservation{}, err
	}
	v.Reference = "stock_counter_" + uuid.NewString()
	v.Reference += "_" + s.sign(v)
	return v, nil
}

// ReadReissue binds two independently read disabled identities. It never
// accepts a reset on the old identity or a used replacement as a baseline.
// As with stock close, this is an observation under T092, not a terminal ACK.
func (s *StockQuotaSource) ReadReissue(ctx context.Context, old, replacement QuotaReadTarget) (QuotaObservation, error) {
	if old.Scope.OwnerID != replacement.Scope.OwnerID || old.Scope.RestoreEpoch != replacement.Scope.RestoreEpoch ||
		old.Scope.Generation != replacement.Scope.Generation || replacement.Scope.IdentityEpoch <= old.Scope.IdentityEpoch ||
		replacement.Scope.IdentityEpoch-old.Scope.IdentityEpoch != 1 || old.Scope.IdentityID == replacement.Scope.IdentityID ||
		old.RemoteRef == replacement.RemoteRef {
		return QuotaObservation{}, ErrCounterProof
	}
	prior, err := s.read(ctx, old)
	if err != nil {
		return QuotaObservation{}, err
	}
	fresh, err := s.read(ctx, replacement)
	if err != nil {
		return QuotaObservation{}, err
	}
	if prior.QuotaCounterScope != old.Scope || fresh.QuotaCounterScope != replacement.Scope ||
		prior.NativeStatus != "DISABLED" || fresh.NativeStatus != "DISABLED" ||
		fresh.Sample.RawLifetime != 0 || fresh.Sample.PeriodCounter != 0 {
		return QuotaObservation{}, ErrCounterProof
	}
	prior.ReplacementID = replacement.Scope.IdentityID
	prior.Reference = "stock_counter_" + uuid.NewString()
	prior.Reference += "_" + s.sign(prior)
	return prior, nil
}

func (s *StockQuotaSource) VerifyCounter(scope QuotaCounterScope, v QuotaObservation, action string) error {
	cut := strings.LastIndex(v.Reference, "_")
	if scope != v.QuotaCounterScope || cut < 0 || !strings.HasPrefix(v.Reference, "stock_counter_") {
		return ErrCounterProof
	}
	base, signature := v.Reference[:cut], v.Reference[cut+1:]
	if _, err := uuid.Parse(strings.TrimPrefix(base, "stock_counter_")); err != nil {
		return ErrCounterProof
	}
	v.Reference = base
	if !hmac.Equal([]byte(signature), []byte(s.sign(v))) {
		return ErrCounterProof
	}
	switch action {
	case "sample":
		if v.ReplacementID == "" {
			return nil
		}
	case "open", "closed":
		if v.ReplacementID == "" && v.NativeStatus == "DISABLED" {
			return nil
		}
	case "reissue":
		if v.NativeStatus == "DISABLED" && validCatalogID(v.ReplacementID) && v.ReplacementID != scope.IdentityID {
			return nil
		}
	}
	// No original-generation attribution, reset or historical proof is
	// inferred from a fresh GET.
	return ErrCounterProof
}
