package v1candidate

import (
	"encoding/json"
	"remnawave-fusion/internal/domain/traffic"
	"strings"
	"time"
)

type RemnawaveCounterIdentity struct {
	ID       int64
	Username string
}

// DecodeActiveRemnawaveCounter maps the locked SDK v3.4.4 UserResponse /
// UserItemInfo / UserTrafficItem shape with exact integers and mandatory fields.
// It proves ONLY payload shape/identity/declarations, never actual NO_RESET,
// restart persistence, terminal enforcement or a closed-generation barrier.
// Baseline/open/reset/reissue proofs are separate; no 0/default is manufactured.
func DecodeActiveRemnawaveCounter(raw []byte, expected RemnawaveCounterIdentity, scope QuotaCounterScope, reference string, at time.Time) (QuotaObservation, error) {
	var out QuotaObservation
	if len(raw) == 0 || len(raw) > 1024*1024 || expected.ID <= 0 || strings.TrimSpace(expected.Username) == "" || !validCatalogID(scope.OwnerID) || !validCatalogID(scope.IdentityID) || !validCatalogID(scope.RestoreEpoch) || scope.IdentityEpoch <= 0 || scope.Generation < 0 || !safeEvidenceRef.MatchString(reference) || at.IsZero() || at.Nanosecond()%1000 != 0 {
		return out, ErrCounterProof
	}
	var envelope struct {
		Response *struct {
			ID       *int64  `json:"id"`
			Username *string `json:"username"`
			Status   *string `json:"status"`
			Strategy *string `json:"trafficLimitStrategy"`
			Limit    *int64  `json:"trafficLimitBytes"`
			Traffic  *struct {
				Used     *int64 `json:"usedTrafficBytes"`
				Lifetime *int64 `json:"lifetimeUsedTrafficBytes"`
			} `json:"userTraffic"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Response == nil {
		return out, ErrCounterProof
	}
	v := envelope.Response
	if v.ID == nil || *v.ID != expected.ID || v.Username == nil || *v.Username != expected.Username || v.Status == nil || v.Strategy == nil || *v.Strategy != "NO_RESET" || v.Limit == nil || *v.Limit <= 0 || v.Traffic == nil || v.Traffic.Used == nil || v.Traffic.Lifetime == nil || *v.Traffic.Used < 0 || *v.Traffic.Lifetime < 0 {
		return out, ErrCounterProof
	}
	if scope.Generation == 0 && *v.Status != "DISABLED" {
		return out, ErrCounterProof
	}
	switch *v.Status {
	case "ACTIVE", "LIMITED", "DISABLED", "EXPIRED":
	default:
		return out, ErrCounterProof
	}
	return QuotaObservation{QuotaCounterScope: scope, Reference: reference, ObservedAt: at.UTC(), NativeStatus: *v.Status, Sample: traffic.CounterSample{IdentityEpoch: scope.IdentityEpoch, Generation: scope.Generation, RawLifetime: *v.Traffic.Lifetime, PeriodCounter: *v.Traffic.Used, NativeLimit: *v.Limit, Limited: *v.Status == "LIMITED"}}, nil
}
