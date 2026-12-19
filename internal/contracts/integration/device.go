// Package integration contains executable, test-only reference contracts for
// unavailable integrations. Application adapters must not import this package.
// Its decisions and simulated terminal evidence do not attest provider support.
package integration

import "sync"

type DeviceTerms struct {
	Revision int64  `json:"revision"`
	Cap      int    `json:"cap"`
	Source   string `json:"source"`
}
type DeviceDecision struct {
	Code     string `json:"code"`
	Occupied int    `json:"occupied"`
	Revision int64  `json:"revision"`
}
type DeviceRegistry struct {
	mu      sync.Mutex
	terms   DeviceTerms
	devices map[string]map[string]bool
}

func NewDeviceRegistry(t DeviceTerms) *DeviceRegistry {
	return &DeviceRegistry{terms: t, devices: map[string]map[string]bool{}}
}
func (r *DeviceRegistry) Admit(hwid, mode string, revision int64) DeviceDecision {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := DeviceDecision{Occupied: len(r.devices), Revision: r.terms.Revision}
	switch {
	case r.terms.Revision <= 0 || r.terms.Cap < 0 || r.terms.Source == "":
		result.Code = "terms_required"
	case revision != r.terms.Revision:
		result.Code = "stale_terms"
	case hwid == "":
		result.Code = "hwid_required"
	case mode != "ordinary" && mode != "bypass":
		result.Code = "mode_invalid"
	case r.devices[hwid] != nil:
		r.devices[hwid][mode] = true
		result.Code = "admitted"
	case len(r.devices) >= r.terms.Cap:
		result.Code = "cap_reached"
	default:
		r.devices[hwid] = map[string]bool{mode: true}
		result.Code = "admitted"
		result.Occupied++
	}
	return result
}

// Increase is a synthetic server-entitlement update, not a purchase endpoint.
// Downgrade/selection policy belongs to T-029, never implicit eviction here.
func (r *DeviceRegistry) Increase(t DeviceTerms) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t.Source == "" || t.Cap < r.terms.Cap || t.Revision <= r.terms.Revision {
		return "invalid_terms_change"
	}
	r.terms = t
	return "updated"
}

// NativeAdmissionGate has no production proof implementation in P006.
// A local registry cannot prove physical HWID identity or block direct URLs.
type NativeAdmissionGate struct{}

func (NativeAdmissionGate) Check() string { return "native_capability_unverified" }
