package nativepanel

import (
	"context"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/entitlement"
)

// FeedBinding is resolved from server-owned identity state, never from an HTTP
// parameter. All canonical identity fields must match before reading secrets.
type FeedBinding struct {
	Identity entitlement.FeedIdentity
	Panel    Binding
}

type FeedBindingSource func(context.Context, entitlement.FeedIdentity) (FeedBinding, error)

// SubscriptionTargets supplies the concrete upstream port of WithR1Feed. It
// does not authorize issuance: canonical admission and final source checks stay
// in UnifiedSubscriptionService. No Panel URL is returned to a client here.
func (r *Reader) SubscriptionTargets(base string, source FeedBindingSource) (func(context.Context, entitlement.FeedIdentity) (string, error), error) {
	u, err := url.Parse(base)
	if r == nil || r.client == nil || source == nil || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || strings.Contains(u.Path, "//") {
		return nil, ErrBinding
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/"
	return func(ctx context.Context, identity entitlement.FeedIdentity) (string, error) {
		id, err := uuid.Parse(identity.ID)
		if err != nil || id == uuid.Nil || identity.Epoch <= 0 || identity.RemoteRef == "" || (identity.Mode != "ordinary" && identity.Mode != "bypass") {
			return "", ErrBinding
		}
		bound, err := source(ctx, identity)
		if err != nil || bound.Identity != identity || bound.Panel.Mode != identity.Mode || !validBinding(bound.Panel) {
			return "", ErrBinding
		}
		credentials, err := r.ReadCredentials(ctx, bound.Panel)
		if err != nil || !credentials.BoundTo(bound.Panel) {
			return "", ErrObservation
		}
		// Copy the configured base on every call; concurrent requests must never
		// mutate a shared URL or reuse another identity's subscription key.
		target := *u
		target.Path += credentials.SubscriptionKey()
		return target.String(), nil
	}, nil
}
