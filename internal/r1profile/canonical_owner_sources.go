package r1profile

import (
	"context"
	"database/sql"
	"net/http"
	"sync/atomic"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/http/admin"
)

type canonicalOwnerGrantKey struct{}
type canonicalOwnerGrantPermit struct {
	principal actor.Principal
	command   v1candidate.OwnerSourceCommand
	policy    string
	used      uint32
}

// canonicalReadOnlyOwnerOperations exposes the existing R1 operations view in
// a closed commercial profile without advertising the command interface.
type canonicalReadOnlyOwnerOperations struct {
	reader admin.OwnerOperationsReader
}

func (o canonicalReadOnlyOwnerOperations) Read(ctx context.Context, owner string, limit int) (v1candidate.OperationsView, error) {
	view, err := o.reader.Read(ctx, owner, limit)
	if err != nil {
		return view, err
	}
	// This profile binds only the read interface. Do not advertise action names
	// that the corresponding POST handler cannot execute.
	view.Actions = []string{}
	return view, nil
}

// Fill the request-local permit only after the current staff session and the
// recipient's published consent have passed in the source transaction.
type canonicalOwnerSourceAuthority struct{}

func (canonicalOwnerSourceAuthority) AuthorizeOwnerSource(ctx context.Context, tx *sql.Tx, p actor.Principal, c v1candidate.OwnerSourceCommand, policy catalog.ServerPolicy) error {
	if err := (canonicalOwnerReadAuthority{}).AuthorizeSales(ctx, tx, p, time.Time{}); err != nil {
		return err
	}
	if c.Days <= 0 {
		return nil
	}
	g, ok := ctx.Value(canonicalOwnerGrantKey{}).(*canonicalOwnerGrantPermit)
	if !ok || g == nil || p.Channel != actor.HTTP {
		return actor.ErrForbidden
	}
	if err := v1candidate.AuthorizeCurrentBenefitConsent(ctx, tx, c.OwnerID); err != nil {
		return err
	}
	var banned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=$1 AND kind='ban')`, c.OwnerID).Scan(&banned); err != nil {
		return err
	}
	if banned {
		return actor.ErrForbidden
	}
	terms, err := catalog.NewPolicy(policy)
	if err != nil {
		return err
	}
	*g = canonicalOwnerGrantPermit{principal: p, command: c, policy: terms.Hash()}
	return nil
}

func authorizeCanonicalOwnerGrant(ctx context.Context, now time.Time, owner string, revision int64, source entitlement.Source, terms catalog.ServerPolicy, days int64) error {
	g, ok := ctx.Value(canonicalOwnerGrantKey{}).(*canonicalOwnerGrantPermit)
	p := actor.FromContext(ctx)
	if !ok || g == nil || p.Authorize(actor.Owner, "") != nil || p.Channel != actor.HTTP || p != g.principal {
		return actor.ErrForbidden
	}
	_, issued, expires, present := p.StaffSessionProof()
	if !present || issued.IsZero() || issued.After(now) || !expires.After(now) {
		return actor.ErrForbidden
	}
	c := g.command
	want := entitlement.Source{Kind: "operator", Ref: c.OwnerID + ":" + c.ID, Actor: p.ID, Reason: c.Reason}
	policy, err := catalog.NewPolicy(terms)
	if err != nil || owner != c.OwnerID || revision != c.ExpectedAccountRevision || days <= 0 || days != c.Days || source != want || policy.Hash() != g.policy {
		return actor.ErrForbidden
	}
	if !atomic.CompareAndSwapUint32(&g.used, 0, 1) {
		return actor.ErrForbidden
	}
	return nil
}

func (s *CanonicalIngress) bindOwnerSources() error {
	sources, err := v1candidate.NewOwnerSources(s.allocator, canonicalOwnerSourceAuthority{}, time.Minute)
	if err != nil {
		return err
	}
	port, err := admin.NewOwnerSourcesHTTP(configuredOwner{sources}, func(context.Context, string) (catalog.ServerPolicy, error) { return catalog.ServerPolicy{}, nil }, s.c.Now, time.Minute, 256)
	if err != nil {
		return err
	}
	s.admin, err = s.admin.WithR1OwnerSources(port)
	if err != nil {
		return err
	}
	sales, err := v1candidate.NewSalesStore(s.security.DB(), s.c.Now, canonicalOwnerReadAuthority{})
	if err != nil {
		return err
	}
	operations, err := v1candidate.NewOwnerOperationsReadOnly(sales)
	if err != nil {
		return err
	}
	s.admin, err = s.admin.WithR1Operations(canonicalReadOnlyOwnerOperations{reader: operations})
	return err
}

func (s *CanonicalIngress) ownerSourceDays(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithValue(r.Context(), canonicalOwnerGrantKey{}, &canonicalOwnerGrantPermit{})
	s.admin.HandleWebAdminAddDays(w, r.WithContext(ctx))
}
