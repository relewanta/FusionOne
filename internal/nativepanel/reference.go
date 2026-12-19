package nativepanel

import (
	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/entitlement"
	"strconv"
	"strings"
)

// BindingReference contains no credential. It pins a server-provisioned numeric
// Panel ID and username, so later username reuse cannot silently change users.
func BindingReference(b Binding) (string, error) {
	if !validBinding(b) {
		return "", ErrBinding
	}
	return "remnawave:" + strconv.Itoa(b.ID) + ":" + b.Username, nil
}

// The existing disabled provisioner persists numeric Panel IDs and gives every
// identity its deterministic rf_<canonical-identity-id> username. Resolve that
// contract without changing stored references or trusting a username lookup alone.
func ProvisionedBinding(identity entitlement.FeedIdentity) (Binding, error) {
	id, err := uuid.Parse(identity.ID)
	if err != nil || id == uuid.Nil || id.String() != identity.ID || identity.Epoch <= 0 {
		return Binding{}, ErrBinding
	}
	if strings.HasPrefix(identity.RemoteRef, "remnawave:") {
		return ParseBindingReference(identity.RemoteRef, identity.Mode)
	}
	n, err := strconv.Atoi(identity.RemoteRef)
	b := Binding{ID: n, Username: "rf_" + strings.ReplaceAll(identity.ID, "-", ""), Mode: identity.Mode}
	if err != nil || !validBinding(b) || strconv.Itoa(n) != identity.RemoteRef {
		return Binding{}, ErrBinding
	}
	return b, nil
}
func ParseBindingReference(ref, mode string) (Binding, error) {
	parts := strings.Split(ref, ":")
	if len(parts) != 3 || parts[0] != "remnawave" {
		return Binding{}, ErrBinding
	}
	id, err := strconv.Atoi(parts[1])
	b := Binding{ID: id, Username: parts[2], Mode: mode}
	if err != nil || !validBinding(b) || strconv.Itoa(id) != parts[1] {
		return Binding{}, ErrBinding
	}
	return b, nil
}
