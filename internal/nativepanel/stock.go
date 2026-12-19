package nativepanel

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
)

type StockBindingSource func(context.Context, v1candidate.VPNWriteScope) (Binding, error)

// StockDriver implements the explicit owner waiver, NOT terminal ACK. Use only
// with AcceptStockObservations and the existing RestoreVPNDriver dispatch guard.
// The key authenticates receipts issued by this process; it is not a server fence.
type StockDriver struct {
	backend  *Backend
	bindings StockBindingSource
	now      func() time.Time
	key      [32]byte
	registry func(context.Context, v1candidate.VPNWriteScope) ([]string, error)
}

const stockWriteTimeout = 8 * time.Second

// Reserve the existing transport deadline plus a local claim margin. A genuine
// timeout/cancellation remains unknown; this does not authorize replay or ACK.
func (*StockDriver) DispatchBudget() time.Duration { return stockWriteTimeout + time.Second }

func NewStockDriver(b *Backend, bindings StockBindingSource, now func() time.Time, acceptedRisk string) (*StockDriver, error) {
	if b == nil || b.reader == nil || bindings == nil || now == nil || acceptedRisk != v1candidate.StockObservationKind {
		return nil, ErrBinding
	}
	d := &StockDriver{backend: b, bindings: bindings, now: now}
	if _, err := rand.Read(d.key[:]); err != nil {
		return nil, ErrBinding
	}
	return d, nil
}

func (*StockDriver) String() string {
	return "[private stock Panel driver; accepted risk, no terminal ACK]"
}
func (d *StockDriver) GoString() string { return d.String() }
func (d *StockDriver) Ready(context.Context) error {
	if d == nil || d.backend == nil || d.bindings == nil || d.now == nil {
		return ErrBinding
	}
	return nil
}

func (d *StockDriver) sign(s v1candidate.VPNWriteScope, c v1candidate.VPNCompletion) string {
	c.Reference = ""
	raw, _ := json.Marshal(struct {
		Scope   v1candidate.VPNWriteScope
		Receipt v1candidate.VPNCompletion
	}{s, c})
	h := hmac.New(sha256.New, d.key[:])
	_, _ = h.Write(raw)
	return "stock_" + hex.EncodeToString(h.Sum(nil))
}

func (d *StockDriver) Write(ctx context.Context, s v1candidate.VPNWriteScope) (v1candidate.VPNCompletion, error) {
	var zero v1candidate.VPNCompletion
	if d.Ready(ctx) != nil || s.Desired.RecoveryHold || s.Desired.OwnerID != s.OwnerID || s.Desired.IdentityEpoch != s.IdentityEpoch || s.Desired.RestoreEpoch != s.RestoreEpoch || s.StartedAt.IsZero() {
		return zero, ErrBinding
	}
	ctx, cancel := context.WithTimeout(ctx, stockWriteTimeout)
	defer cancel()
	// Freeze absolute fields across asynchronous SDK calls.
	s.Desired.Native.Squads = append([]string(nil), s.Desired.Native.Squads...)
	if s.Desired.Native.Devices != nil {
		v := *s.Desired.Native.Devices
		s.Desired.Native.Devices = &v
	}
	if s.Desired.Native.Expiry != nil {
		v := *s.Desired.Native.Expiry
		s.Desired.Native.Expiry = &v
	}
	if s.Desired.Native.TrafficLimitBytes != nil {
		v := *s.Desired.Native.TrafficLimitBytes
		s.Desired.Native.TrafficLimitBytes = &v
	}
	binding, err := d.bindings(ctx, s)
	if err != nil || binding.Mode != s.Desired.Mode || !validBinding(binding) {
		return zero, ErrBinding
	}
	if err = d.backend.ValidateTarget(binding, s.Desired.Native); err != nil {
		return zero, errors.Join(v1candidate.VPNDiagnostic("native_target_invalid"), err)
	}
	if d.registry != nil && s.Desired.Native.Enabled {
		active, e := d.registry(ctx, s)
		if e != nil {
			return zero, v1candidate.VPNDiagnostic("native_hwid_registry")
		}
		if e = d.backend.PruneHardware(ctx, binding, active); e != nil {
			if errors.Is(e, ErrWriteUnknown) {
				return zero, v1candidate.VPNDiagnostic("native_hwid_delete_unknown")
			}
			return zero, v1candidate.VPNDiagnostic("native_hwid_read_failed")
		}
	}
	if _, err = d.backend.Apply(ctx, binding, s.Desired.Native); err != nil {
		if errors.Is(err, ErrTarget) {
			return zero, errors.Join(v1candidate.VPNDiagnostic("native_target_invalid"), ErrTarget)
		}
		if errors.Is(err, ErrPreflightNotDispatched) {
			return zero, errors.Join(v1candidate.VPNDiagnostic(PreflightDiagnostic(err)), err)
		}
		if !errors.Is(err, ErrWriteUnknown) {
			return zero, v1candidate.VPNDiagnostic("native_panel_preflight_failed")
		}
		return zero, errors.Join(v1candidate.VPNDiagnostic("native_patch_unknown"), err)
	}
	// A successful PATCH is followed by the existing bounded exact observations.
	// Neither result is promoted to a terminal receipt or data-plane proof.
	samples, err := d.backend.ObserveTarget(ctx, binding, s.Desired.Native)
	if err != nil || !samples.ObservedFor(binding, s.Desired.Native) {
		return zero, errors.Join(v1candidate.VPNDiagnostic("native_observation_failed"), ErrObservation)
	}
	at := d.now().UTC().Truncate(time.Microsecond)
	c := v1candidate.VPNCompletion{Kind: v1candidate.StockObservationKind, StockObservedAt: at, ObservedAt: at,
		ReadbackKnown: true, Observed: s.Desired.Native, RegistryRevision: s.Desired.RegistryRevision, RegistryHash: s.Desired.RegistryHash}
	if s.Desired.Native.Enabled {
		c.ObservedStatus = "ACTIVE"
	} else {
		c.ObservedStatus = "DISABLED"
	}
	c.Reference = d.sign(s, c)
	return c, nil
}

// No write retry, including after timeout/restart. GET cannot resolve a lost
// operation. The durable unknown remains visible for operator intervention.
func (d *StockDriver) Resolve(context.Context, v1candidate.VPNWriteScope) (v1candidate.VPNCompletion, error) {
	return v1candidate.VPNCompletion{}, v1candidate.ErrVPNUnknown
}

// ObserveCurrent performs bounded read-only reconciliation for the canonical
// worker. The signed receipt records only the stable Panel snapshot. It never
// claims Node application or remote quiescence.
func (d *StockDriver) ObserveCurrent(ctx context.Context, s v1candidate.VPNWriteScope, current v1candidate.VPNDesired) (v1candidate.VPNCompletion, error) {
	var zero v1candidate.VPNCompletion
	if d.Ready(ctx) != nil || s.StartedAt.IsZero() || current.RecoveryHold || current.OwnerID != s.OwnerID || current.Mode != s.Desired.Mode || current.RemoteRef != s.Desired.RemoteRef || current.IdentityEpoch != s.IdentityEpoch || current.RestoreEpoch != s.RestoreEpoch {
		return zero, ErrBinding
	}
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	binding, err := d.bindings(ctx, s)
	if err != nil || binding.Mode != current.Mode || !validBinding(binding) {
		return zero, ErrBinding
	}
	observation, err := d.backend.ObserveStable(ctx, binding)
	if err != nil {
		return zero, errors.Join(v1candidate.VPNDiagnostic(PreflightDiagnostic(err)), ErrObservation)
	}
	if d.registry != nil && current.Native.Enabled && observation.status == "ACTIVE" {
		// An ambiguous dispatch may have stopped before or during a HWID
		// deletion. User fields alone do not confirm the admitted registry.
		registryScope := s
		registryScope.CurrentDesired = current
		active, err := d.registry(ctx, registryScope)
		if err != nil {
			return zero, v1candidate.VPNDiagnostic("native_panel_state_conflict")
		}
		allowed, err := permittedHWIDs(active)
		if err != nil {
			return zero, v1candidate.VPNDiagnostic("native_panel_state_conflict")
		}
		hardware, err := d.backend.reader.ReadHardware(ctx, binding)
		if err != nil {
			return zero, errors.Join(v1candidate.VPNDiagnostic(PreflightDiagnostic(err)), ErrObservation)
		}
		if !hardware.permittedBy(allowed) {
			return zero, v1candidate.VPNDiagnostic("native_panel_state_conflict")
		}
	}
	at := d.now().UTC().Truncate(time.Microsecond)
	observed := observation.target()
	c := v1candidate.VPNCompletion{Kind: v1candidate.StockObservationKind, StockObservedAt: at, ObservedAt: at, ReadbackKnown: true, Observed: observed, ObservedStatus: observation.status, RegistryRevision: current.RegistryRevision, RegistryHash: current.RegistryHash}
	c.Reference = d.sign(s, c)
	return c, nil
}

// ResolveCurrent performs read-only T-092 reconciliation of the latest
// canonical absolute target. Two exact stable Panel reads are required. This
// is deliberately a stock observation, never terminal/quiescence proof, and
// it does not repeat the ambiguous PATCH.
func (d *StockDriver) ResolveCurrent(ctx context.Context, s v1candidate.VPNWriteScope, current v1candidate.VPNDesired) (v1candidate.VPNCompletion, error) {
	c, err := d.ObserveCurrent(ctx, s, current)
	if err != nil {
		return v1candidate.VPNCompletion{}, err
	}
	binding, err := d.bindings(ctx, s)
	if err != nil || !d.backend.matchesStatusAndTarget(binding, c.ObservedStatus, c.Observed, current.Native) {
		return v1candidate.VPNCompletion{}, errors.Join(v1candidate.VPNDiagnostic("native_observation_failed"), ErrObservation)
	}
	return c, nil
}

func (d *StockDriver) VerifyCompletion(s v1candidate.VPNWriteScope, c v1candidate.VPNCompletion) error {
	if d == nil || c.Kind != v1candidate.StockObservationKind || !c.TerminalAt.IsZero() || c.StockObservedAt.IsZero() || !c.ReadbackKnown || !c.StockObservedAt.Equal(c.ObservedAt) || !hmac.Equal([]byte(c.Reference), []byte(d.sign(s, c))) {
		return v1candidate.ErrVPNTerminal
	}
	return nil
}

// Startup-only immutable binding. Default standalone drivers do not claim to
// reconcile a Fusion registry; the canonical serving profile always binds it.
func (d *StockDriver) WithHWIDRegistry(read func(context.Context, v1candidate.VPNWriteScope) ([]string, error)) (*StockDriver, error) {
	if d == nil || read == nil || d.registry != nil {
		return nil, ErrBinding
	}
	bound := *d
	bound.registry = read
	return &bound, nil
}
