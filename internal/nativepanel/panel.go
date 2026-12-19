// Package nativepanel maps canonical absolute targets to the pinned Remnawave
// SDK and reads identity-bound native state. It supplies NO terminal/fencing or
// hardware-authentication proof. A matching readback is never a VPNCompletion.
package nativepanel

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/ogen-go/ogen/validate"
	"remnawave-fusion/internal/db/v1candidate"
)

var ErrBinding = errors.New("native_panel_binding_required")
var ErrTarget = errors.New("native_absolute_target_invalid")
var ErrObservation = errors.New("native_panel_observation_unavailable")

type panelReadFailure string

func (e panelReadFailure) Error() string { return string(e) }

// PreflightDiagnostic returns only a bounded category suitable for persistence.
// It never returns provider messages, URLs, response bodies, usernames or tokens.
func PreflightDiagnostic(err error) string {
	var failure panelReadFailure
	if errors.As(err, &failure) {
		return string(failure)
	}
	return "panel_read_other"
}

func classifyPanelReadFailure(err error) string {
	var statusErr *validate.UnexpectedStatusCodeError
	if errors.As(err, &statusErr) && statusErr.StatusCode >= 100 && statusErr.StatusCode <= 599 {
		status := statusErr.StatusCode
		if status == 401 || status == 403 {
			return "panel_read_authorization_" + strconv.Itoa(status)
		}
		return "panel_read_http_" + strconv.Itoa(status)
	}
	var status interface{ GetStatusCode() remapi.OptInt }
	if errors.As(err, &status) {
		if value, ok := status.GetStatusCode().Get(); ok && value >= 100 && value <= 599 {
			if value == 401 || value == 403 {
				return "panel_read_authorization_" + strconv.Itoa(value)
			}
			return "panel_read_http_" + strconv.Itoa(value)
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "panel_read_timeout"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "panel_read_timeout"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return "panel_read_connection"
	}
	if errors.As(err, &netErr) {
		return "panel_read_connection"
	}
	if strings.Contains(err.Error(), `security "Authorization"`) || strings.Contains(err.Error(), "security requirement is not satisfied") {
		return "panel_read_authorization_config"
	}
	if strings.Contains(err.Error(), "decode") || strings.Contains(err.Error(), "content type") || strings.Contains(err.Error(), "unexpected status code") {
		return "panel_read_invalid_response"
	}
	return "panel_read_other"
}

func classifyPanelReadResponse(response any) string {
	if _, ok := response.(*remapi.InternalServerError); ok {
		return "panel_read_http_500"
	}
	status, ok := response.(interface{ GetStatusCode() remapi.OptInt })
	if !ok {
		return "panel_read_invalid_response"
	}
	value, ok := status.GetStatusCode().Get()
	if !ok || value < 100 || value > 599 {
		return "panel_read_invalid_response"
	}
	if value == 401 || value == 403 {
		return "panel_read_authorization_" + strconv.Itoa(value)
	}
	return "panel_read_http_" + strconv.Itoa(value)
}

var username = regexp.MustCompile(`^[A-Za-z0-9_-]{3,64}$`)

// Binding must come from verified provisioning/identity state, never a request
// body. Username lookup is pinned to the numeric ID to reject name reuse.
type Binding struct {
	ID             int
	Username, Mode string
}

func validBinding(b Binding) bool {
	return b.ID > 0 && username.MatchString(b.Username) && (b.Mode == "ordinary" || b.Mode == "bypass")
}

// BuildUpdate performs no I/O. A terminal-capable executor must authorize and
// send the returned plan; callers cannot use it as an execution/admission ACK.
// It never resets usage, changes identity credentials, or creates an account.
func BuildUpdate(b Binding, t v1candidate.VPNNativeTarget) (*remapi.UpdateUserBody, error) {
	if !validBinding(b) {
		return nil, ErrBinding
	}
	body := &remapi.UpdateUserBody{ID: remapi.NewOptInt(b.ID), Status: remapi.NewOptUpdateUserBodyStatus(remapi.UpdateUserBodyStatusDISABLED)}
	if !t.Enabled {
		return body, nil
	}
	if t.Devices == nil || *t.Devices < 1 || *t.Devices > 1<<31-1 || t.Expiry == nil || t.Expiry.IsZero() || len(t.Squads) == 0 {
		return nil, ErrTarget
	}
	groups := make([]uuid.UUID, 0, len(t.Squads))
	seen := map[uuid.UUID]bool{}
	for _, raw := range t.Squads {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil || seen[id] {
			return nil, ErrTarget
		}
		seen[id] = true
		groups = append(groups, id)
	}
	body.Status = remapi.NewOptUpdateUserBodyStatus(remapi.UpdateUserBodyStatusACTIVE)
	body.ExpireAt = remapi.NewOptDateTime(t.Expiry.UTC()) // Never silently round contractual expiry.
	body.HwidDeviceLimit = remapi.OptNilInt{Value: int(*t.Devices), Set: true}
	body.ActiveInternalSquads = groups
	if b.Mode == "bypass" {
		// JSON/JavaScript integer safety is only an upper serialization bound,
		// not evidence of the Panel's actual supported maximum.
		if t.TrafficLimitBytes == nil || *t.TrafficLimitBytes <= 0 || *t.TrafficLimitBytes > 1<<53-1 || *t.TrafficLimitBytes > int64(^uint(0)>>1) || t.TrafficStrategy != "NO_RESET" {
			return nil, ErrTarget
		}
		body.TrafficLimitBytes = remapi.NewOptInt(int(*t.TrafficLimitBytes))
		body.TrafficLimitStrategy = remapi.NewOptUpdateUserBodyTrafficLimitStrategy(remapi.UpdateUserBodyTrafficLimitStrategyNORESET)
	} else if t.TrafficLimitBytes != nil || t.TrafficStrategy != "" {
		return nil, ErrTarget
	}
	return body, nil
}

type Reader struct{ client *remapi.ClientExt }

func NewReader(c *remapi.ClientExt) (*Reader, error) {
	if c == nil {
		return nil, ErrBinding
	}
	return &Reader{c}, nil
}
func (*Reader) String() string   { return "[private native panel reader]" }
func (*Reader) GoString() string { return "[private native panel reader]" }

// Observation intentionally exposes neither SDK credentials/URLs nor a Known/
// verified flag writable by a caller. It attests a GET snapshot, not quiescence.
type Observation struct {
	bound    Binding
	status   string
	devices  *int64
	expiry   time.Time
	squads   []string
	bytes    int64
	strategy string
}

func (Observation) String() string   { return "[private native panel observation; no terminal proof]" }
func (Observation) GoString() string { return "[private native panel observation; no terminal proof]" }

func (r *Reader) Observe(ctx context.Context, b Binding) (Observation, error) {
	u, err := r.readUser(ctx, b)
	if err != nil {
		return Observation{}, err
	}
	return observation(b, u), nil
}

func (r *Reader) readUser(ctx context.Context, b Binding) (remapi.UserItemInfo, error) {
	if r == nil || r.client == nil || !validBinding(b) {
		return remapi.UserItemInfo{}, ErrBinding
	}
	response, err := r.client.Users().GetUserByUsername(ctx, b.Username)
	if err != nil {
		return remapi.UserItemInfo{}, errors.Join(ErrObservation, panelReadFailure(classifyPanelReadFailure(err)))
	} // SDK errors may contain private response/URL data.
	v, ok := response.(*remapi.UserResponse)
	if !ok {
		return remapi.UserItemInfo{}, errors.Join(ErrObservation, panelReadFailure(classifyPanelReadResponse(response)))
	}
	u := v.Response
	if u.ID != b.ID || u.Username != b.Username {
		return remapi.UserItemInfo{}, errors.Join(ErrBinding, panelReadFailure("panel_read_identity_mismatch"))
	}
	return u, nil
}

func observation(b Binding, u remapi.UserItemInfo) Observation {
	o := Observation{bound: b, status: string(u.Status), expiry: u.ExpireAt, bytes: int64(u.TrafficLimitBytes), strategy: string(u.TrafficLimitStrategy)}
	if !u.HwidDeviceLimit.Null {
		cap := int64(u.HwidDeviceLimit.Value)
		o.devices = &cap
	}
	for _, group := range u.ActiveInternalSquads {
		o.squads = append(o.squads, group.UUID.String())
	}
	return o
}

func (o Observation) Matches(b Binding, t v1candidate.VPNNativeTarget) bool {
	if o.bound != b || !validBinding(b) {
		return false
	}
	if _, err := BuildUpdate(b, t); err != nil {
		return false
	}
	if !t.Enabled {
		return o.status == "DISABLED"
	}
	if o.status != "ACTIVE" || o.devices == nil || *o.devices != *t.Devices || !o.expiry.Equal(*t.Expiry) || len(o.squads) != len(t.Squads) {
		return false
	}
	a, c := append([]string(nil), o.squads...), []string{}
	for _, raw := range t.Squads {
		c = append(c, uuid.MustParse(raw).String())
	}
	sort.Strings(a)
	sort.Strings(c)
	for i := range a {
		if a[i] != c[i] {
			return false
		}
	}
	if b.Mode == "bypass" {
		return o.bytes == *t.TrafficLimitBytes && o.strategy == t.TrafficStrategy
	}
	return o.bytes == 0 // An unexpected finite cap is not an exact ordinary readback.
}

func (o Observation) target() v1candidate.VPNNativeTarget {
	target := v1candidate.VPNNativeTarget{Enabled: o.status == "ACTIVE", Expiry: &o.expiry, Squads: append([]string(nil), o.squads...)}
	if o.devices != nil {
		value := *o.devices
		target.Devices = &value
	}
	if o.bytes > 0 {
		value := o.bytes
		target.TrafficLimitBytes = &value
		target.TrafficStrategy = o.strategy
	}
	return target
}

func (b *Backend) matchesStatusAndTarget(binding Binding, status string, observed, target v1candidate.VPNNativeTarget) bool {
	if !validBinding(binding) {
		return false
	}
	if target.Enabled {
		return status == "ACTIVE" && sameTarget(observed, target)
	}
	return status == "DISABLED" && sameTarget(observed, target)
}

func sameTarget(a, b v1candidate.VPNNativeTarget) bool {
	if a.Enabled != b.Enabled {
		return false
	}
	if !a.Enabled {
		return true
	}
	if a.Devices == nil || b.Devices == nil || *a.Devices != *b.Devices || a.Expiry == nil || b.Expiry == nil || !a.Expiry.Equal(*b.Expiry) || a.TrafficStrategy != b.TrafficStrategy {
		return false
	}
	if (a.TrafficLimitBytes == nil) != (b.TrafficLimitBytes == nil) || (a.TrafficLimitBytes != nil && *a.TrafficLimitBytes != *b.TrafficLimitBytes) || len(a.Squads) != len(b.Squads) {
		return false
	}
	x, y := append([]string(nil), a.Squads...), append([]string(nil), b.Squads...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}
