// Package actor defines the shared actor/policy vocabulary for trusted adapters.
// A Principal is established after authentication/current membership lookup. It
// does not authenticate JWT, Telegram senders, provider events or queue payloads.
package actor

import (
	"context"
	"errors"
	"time"
)

type Kind string
type Channel string
type Action string

const (
	User           Kind    = "user"
	Staff          Kind    = "staff"
	Worker         Kind    = "worker"
	HTTP           Channel = "http"
	Telegram       Channel = "telegram"
	Job            Channel = "worker"
	Support        Action  = "support"
	Owner          Action  = "owner"
	Self           Action  = "self"
	FulfillPayment Action  = "fulfill_payment"
)

var ErrForbidden = errors.New("actor_forbidden")

type Principal struct {
	Kind         Kind
	Channel      Channel
	ID           string
	Role         string
	AccountID    string
	staffSession *staffSessionProof
}

func (p Principal) Authorize(action Action, account string) error {
	if p.ID == "" {
		return ErrForbidden
	}
	switch action {
	case Support, Owner:
		if p.Kind != Staff || (p.Channel != HTTP && p.Channel != Telegram) {
			return ErrForbidden
		}
		if p.Role == "admin" || (action == Support && p.Role == "moderator") {
			return nil
		}
	case Self:
		if p.Kind == User && (p.Channel == HTTP || p.Channel == Telegram) && account != "" && account != "00000000-0000-0000-0000-000000000000" && p.ID == account {
			return nil
		}
	case FulfillPayment:
		if p.Kind == Worker && p.Channel == Job && account != "" && account != "00000000-0000-0000-0000-000000000000" && p.AccountID == account {
			return nil
		}
	}
	return ErrForbidden
}

type contextKey struct{}

// WithContext preserves cancellation and deadline; values are copied, not shared pointers.
func WithContext(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}
func FromContext(ctx context.Context) Principal {
	if ctx == nil {
		return Principal{}
	}
	p, _ := ctx.Value(contextKey{}).(Principal)
	return p
}

// Session evidence is established only by the authenticated HTTP adapter. It
// contains a fingerprint, never a bearer token, and is not JSON-serializable.
// Direct trusted in-process principals are not bearer-session authentication.
type staffSessionProof struct {
	fingerprint     string
	issued, expires time.Time
}

func (p Principal) WithStaffSession(fingerprint string, issued, expires time.Time) Principal {
	p.staffSession = &staffSessionProof{fingerprint, issued, expires}
	return p
}
func (p Principal) StaffSessionProof() (fingerprint string, issued, expires time.Time, present bool) {
	if p.staffSession == nil {
		return "", time.Time{}, time.Time{}, false
	}
	return p.staffSession.fingerprint, p.staffSession.issued, p.staffSession.expires, true
}

func (staffSessionProof) String() string { return "[private staff session proof]" }
