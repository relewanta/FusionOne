package nativepanel

import (
	"context"
	"crypto/subtle"
	"errors"
	"regexp"
	"sort"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"remnawave-fusion/internal/db/v1candidate"
)

var ErrWriteUnknown = errors.New("native_panel_write_outcome_requires_terminal_resolution")

// ErrPreflightNotDispatched identifies a failed read/validation before any
// modifying Panel request is invoked. Callers may retry only this class.
var ErrPreflightNotDispatched = errors.New("native_panel_preflight_not_dispatched")
var subscriptionKey = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

// Backend is the concrete SDK transport used BELOW a durable terminal executor.
// It is deliberately not VPNDriver: neither a PATCH response nor these snapshots
// exclude delayed Panel/Node work. In particular callers must never retry Apply
// after a timeout, lease expiry or restart; resolve the original attempt first.
type Backend struct {
	reader               *Reader
	millisecondTransport bool
}

func NewBackend(c *remapi.ClientExt) (*Backend, error) {
	r, err := NewReader(c)
	if err != nil {
		return nil, err
	}
	return &Backend{reader: r}, nil
}

// NewMillisecondBackend requires the SDK client to use MillisecondTransport.
// The stock Panel is known to retain milliseconds, not arbitrary microseconds.
func NewMillisecondBackend(c *remapi.ClientExt) (*Backend, error) {
	b, err := NewBackend(c)
	if err == nil {
		b.millisecondTransport = true
	}
	return b, err
}
func (*Backend) String() string   { return "[private native panel backend; no terminal proof]" }
func (*Backend) GoString() string { return "[private native panel backend; no terminal proof]" }

// ValidateTarget must run before any HWID mutation or Panel update.
func (b *Backend) ValidateTarget(binding Binding, target v1candidate.VPNNativeTarget) error {
	if b == nil || b.reader == nil {
		return ErrBinding
	}
	if _, err := BuildUpdate(binding, target); err != nil {
		return err
	}
	if target.Enabled && target.Expiry.Nanosecond() != 0 && (!b.millisecondTransport || target.Expiry.Nanosecond()%int(time.Millisecond) != 0) {
		return ErrTarget
	}
	return nil
}

// Apply issues exactly one SDK update, without a transport-level retry. Once the
// call has begun, every failure is unknown, including a response that cannot be
// decoded or belongs to another identity. No completion receipt is minted.
func (b *Backend) Apply(ctx context.Context, binding Binding, target v1candidate.VPNNativeTarget) (Observation, error) {
	if err := b.ValidateTarget(binding, target); err != nil {
		return Observation{}, err
	}
	body, err := BuildUpdate(binding, target)
	if err != nil {
		return Observation{}, err
	}
	current, err := b.reader.readUser(ctx, binding)
	if err != nil {
		return Observation{}, errors.Join(ErrPreflightNotDispatched, err)
	}
	var response any
	if !target.Enabled && (current.Status == remapi.UserItemInfoStatusEXPIRED || current.Status == remapi.UserItemInfoStatusLIMITED) {
		// Panel 3.4.7 PATCH only sets DISABLED from ACTIVE. Use the disable
		// action for expired and quota-limited users.
		response, err = b.reader.client.Users().DisableUser(ctx, binding.ID)
	} else {
		if target.Enabled && target.Expiry.Nanosecond() != 0 {
			ctx = withExactExpiry(ctx, *target.Expiry)
		}
		response, err = b.reader.client.Users().UpdateUser(ctx, body)
	}
	// The stock Panel quota stops new work but does not necessarily terminate
	// already-established bypass streams. Its scoped drop operation is the
	// supported follow-up after the exact user has been observed disabled. Use
	// the groups from the pre-write read: some Panel responses omit/clear active
	// groups once the disable transition has been applied, but existing Node
	// connections still need to be targeted by the groups that admitted them.
	// A transport error or non-202 response remains unknown; never retry this
	// sequence after an ambiguous write.
	if binding.Mode == "bypass" && !target.Enabled && (current.Status != remapi.UserItemInfoStatusDISABLED || len(current.ActiveInternalSquads) > 0) {
		nodeUUIDs, nodesErr := bypassAccessibleNodeUUIDs(ctx, b.reader.client, current.ActiveInternalSquads)
		if nodesErr != nil {
			return Observation{}, ErrWriteUnknown
		}
		dropBy := remapi.NewDropConnectionsBodyDropBy0DropConnectionsBodyDropBy(remapi.DropConnectionsBodyDropBy0{
			By: remapi.DropConnectionsBodyDropBy0ByUserIds, UserIds: []int{binding.ID},
		})
		targetNodes := remapi.NewDropConnectionsBodyTargetNodes1DropConnectionsBodyTargetNodes(remapi.DropConnectionsBodyTargetNodes1{
			Target: remapi.DropConnectionsBodyTargetNodes1TargetSpecificNodes, NodeUuids: nodeUUIDs,
		})
		result, dropErr := b.reader.client.Connections().DropConnections(ctx, &remapi.DropConnectionsBody{DropBy: dropBy, TargetNodes: targetNodes})
		if dropErr != nil {
			return Observation{}, ErrWriteUnknown
		}
		if _, accepted := result.(*remapi.ConnectionsDropConnectionsAccepted); !accepted {
			return Observation{}, ErrWriteUnknown
		}
	}
	// Still attempt the scoped connection drop after a Panel disable response
	// that cannot be decoded. The restriction request has already been issued,
	// and the pre-write identity/group snapshot safely scopes existing sessions;
	// however, the unknown write is never promoted to a success receipt.
	if err != nil {
		return Observation{}, ErrWriteUnknown
	}
	u, ok := response.(*remapi.UserResponse)
	if !ok || u.Response.ID != binding.ID || u.Response.Username != binding.Username {
		return Observation{}, ErrWriteUnknown
	}
	o := observation(binding, u.Response)
	if !o.Matches(binding, target) {
		return Observation{}, ErrWriteUnknown
	}
	return o, nil
}

func bypassAccessibleNodeUUIDs(ctx context.Context, client *remapi.ClientExt, squads []remapi.ActiveInternalSquad) ([]uuid.UUID, error) {
	if client == nil || len(squads) == 0 || len(squads) > 512 {
		return nil, ErrBinding
	}
	seenSquads := make(map[uuid.UUID]struct{}, len(squads))
	seenNodes := make(map[uuid.UUID]struct{})
	for _, squad := range squads {
		if squad.UUID == uuid.Nil {
			return nil, ErrBinding
		}
		if _, duplicate := seenSquads[squad.UUID]; duplicate {
			continue
		}
		seenSquads[squad.UUID] = struct{}{}
		result, err := client.InternalSquad().GetInternalSquadAccessibleNodes(ctx, squad.UUID.String())
		if err != nil {
			return nil, ErrObservation
		}
		accessible, ok := result.(*remapi.GetInternalSquadAccessibleNodesResponse)
		if !ok || accessible.Response.SquadUuid != squad.UUID || len(accessible.Response.AccessibleNodes) > 512 {
			return nil, ErrObservation
		}
		for _, node := range accessible.Response.AccessibleNodes {
			if node.UUID == uuid.Nil {
				return nil, ErrObservation
			}
			seenNodes[node.UUID] = struct{}{}
		}
	}
	if len(seenNodes) == 0 {
		return nil, ErrObservation
	}
	nodes := make([]uuid.UUID, 0, len(seenNodes))
	for node := range seenNodes {
		nodes = append(nodes, node)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].String() < nodes[j].String() })
	return nodes, nil
}

// Credentials are sensitive even for a disabled account. Only an authenticated
// issuance path may call the explicit accessors. Never JSON/log an SDK response.
// Possession of these credentials does NOT authenticate a physical device/HWID.
type Credentials struct {
	bound Binding
	vless uuid.UUID
	short string
}

func (Credentials) String() string            { return "[private native credentials]" }
func (Credentials) GoString() string          { return "[private native credentials]" }
func (c Credentials) VLESS() uuid.UUID        { return c.vless }
func (c Credentials) SubscriptionKey() string { return c.short }
func (c Credentials) BoundTo(b Binding) bool {
	return validBinding(b) && c.bound == b && c.vless != uuid.Nil && c.short != ""
}

func (r *Reader) ReadCredentials(ctx context.Context, b Binding) (Credentials, error) {
	u, err := r.readUser(ctx, b)
	if err != nil {
		return Credentials{}, err
	}
	// Short keys form a URL path segment. Reject hostile or missing response data.
	if u.VlessUuid == uuid.Nil || !subscriptionKey.MatchString(u.ShortUuid) {
		return Credentials{}, ErrObservation
	}
	return Credentials{bound: b, vless: u.VlessUuid, short: u.ShortUuid}, nil
}

// HardwareSnapshot is a private Panel registry snapshot, NOT authenticated HWID
// admission or proof that direct credentials enforce the shared Fusion registry.
type HardwareSnapshot struct {
	bound Binding
	hwids []string
}

func (HardwareSnapshot) String() string   { return "[private panel HWID snapshot; no admission proof]" }
func (HardwareSnapshot) GoString() string { return "[private panel HWID snapshot; no admission proof]" }
func (h HardwareSnapshot) Count() int     { return len(h.hwids) }
func (h HardwareSnapshot) Contains(b Binding, hwid string) bool {
	if h.bound != b || !validBinding(b) || hwid == "" {
		return false
	}
	found := 0
	for _, v := range h.hwids {
		found |= subtle.ConstantTimeCompare([]byte(v), []byte(hwid))
	}
	return found == 1
}

func (r *Reader) ReadHardware(ctx context.Context, b Binding) (HardwareSnapshot, error) {
	if _, err := r.readUser(ctx, b); err != nil {
		return HardwareSnapshot{}, err
	}
	response, err := r.client.HwidUserDevices().GetUserHwidDevices(ctx, b.ID)
	if err != nil {
		return HardwareSnapshot{}, ErrObservation
	}
	v, ok := response.(*remapi.HwidDevicesResponse)
	if !ok || v.Response.Total != len(v.Response.Devices) {
		return HardwareSnapshot{}, ErrObservation
	}
	h := HardwareSnapshot{bound: b}
	seen := map[string]bool{}
	for _, d := range v.Response.Devices {
		if d.UserId != b.ID || d.Hwid == "" || len(d.Hwid) > 1024 || seen[d.Hwid] {
			return HardwareSnapshot{}, ErrBinding
		}
		seen[d.Hwid] = true
		h.hwids = append(h.hwids, d.Hwid)
	}
	return h, nil
}
