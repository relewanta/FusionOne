package r1profile

import (
	"context"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
	"sync/atomic"
	"time"
)

// Request-local capability is filled ONLY from the definition under the same
// transaction's row lock. Stock, eligibility, consent and policy fences remain
// in PromoStore; no new budget/default and no independent expiry writer.
type canonicalPromoGrantPermit struct {
	ref, policy    string
	revision, days int64
	used           uint32
}
type canonicalPromoNonpaid struct{ now func() time.Time }

func (a canonicalPromoNonpaid) AuthorizeNonpaid(ctx context.Context, owner string, revision int64, source entitlement.Source, terms catalog.ServerPolicy, days int64) error {
	if source.Kind == "operator" {
		if a.now == nil {
			return actor.ErrForbidden
		}
		return authorizeCanonicalOwnerGrant(ctx, a.now(), owner, revision, source, terms, days)
	}
	p := actor.FromContext(ctx)
	proof, ok := ctx.Value(canonicalPromoSessionKey{}).(canonicalPromoSession)
	if a.now == nil || !ok || proof.grant == nil || p.Authorize(actor.Self, owner) != nil || p.Channel != actor.HTTP || proof.owner != owner {
		return actor.ErrForbidden
	}
	at := a.now()
	g := proof.grant
	if proof.issued.IsZero() || proof.issued.After(at) || !proof.expires.After(at) || proof.fingerprint == "" || proof.epoch == "" || g.ref == "" || g.revision != revision || g.days != days || days <= 0 || source.Kind != "promo_days" || source.Ref != g.ref || source.OrderID != "" || source.Actor != owner || source.Reason != "promo_redemption" {
		return actor.ErrForbidden
	}
	policy, err := catalog.NewPolicy(terms)
	if err != nil || policy.Hash() != g.policy {
		return actor.ErrForbidden
	}
	if !atomic.CompareAndSwapUint32(&g.used, 0, 1) {
		return actor.ErrForbidden
	}
	return nil
}
