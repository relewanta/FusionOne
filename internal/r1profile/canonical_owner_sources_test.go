package r1profile

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
)

func TestCanonicalOwnerNonpaidPermitIsExactAndSingleUse(t *testing.T) {
	require.ErrorIs(t, v1candidate.AuthorizeCurrentBenefitConsent(t.Context(), nil, uuid.NewString()), actor.ErrForbidden)
	now := time.Now().UTC()
	p := actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "1", Role: "admin"}.WithStaffSession("fixture", now.Add(-time.Minute), now.Add(time.Hour))
	c := v1candidate.OwnerSourceCommand{ID: uuid.NewString(), OwnerID: uuid.NewString(), Days: 3, ExpectedAccountRevision: 1, Reason: "fixture_source"}
	policy, err := catalog.NewPolicy(catalog.ServerPolicy{ID: uuid.NewString(), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{uuid.NewString()}})
	require.NoError(t, err)
	source := entitlement.Source{Kind: "operator", Ref: c.OwnerID + ":" + c.ID, Actor: p.ID, Reason: c.Reason}
	a := canonicalPromoNonpaid{now: func() time.Time { return now }}
	ctx := actor.WithContext(t.Context(), p)
	require.ErrorIs(t, a.AuthorizeNonpaid(ctx, c.OwnerID, 1, source, policy.Snapshot(), 3), actor.ErrForbidden)
	g := &canonicalOwnerGrantPermit{principal: p, command: c, policy: policy.Hash()}
	ctx = context.WithValue(ctx, canonicalOwnerGrantKey{}, g)
	for _, bad := range []entitlement.Source{{Kind: "trial"}, {Kind: "operator", Ref: source.Ref, Actor: p.ID, Reason: "other"}, {Kind: "operator", Ref: source.Ref, Actor: p.ID, Reason: c.Reason, OrderID: uuid.NewString()}} {
		require.ErrorIs(t, a.AuthorizeNonpaid(ctx, c.OwnerID, 1, bad, policy.Snapshot(), 3), actor.ErrForbidden)
	}
	require.ErrorIs(t, a.AuthorizeNonpaid(ctx, c.OwnerID, 2, source, policy.Snapshot(), 3), actor.ErrForbidden)
	require.ErrorIs(t, a.AuthorizeNonpaid(ctx, c.OwnerID, 1, source, policy.Snapshot(), 4), actor.ErrForbidden)
	require.ErrorIs(t, a.AuthorizeNonpaid(ctx, uuid.NewString(), 1, source, policy.Snapshot(), 3), actor.ErrForbidden)
	changed := policy.Snapshot()
	changed.SquadUUIDs = []string{uuid.NewString()}
	require.ErrorIs(t, a.AuthorizeNonpaid(ctx, c.OwnerID, 1, source, changed, 3), actor.ErrForbidden)
	for _, at := range []time.Time{now.Add(-2 * time.Minute), now.Add(2 * time.Hour)} {
		closed := canonicalPromoNonpaid{now: func() time.Time { return at }}
		require.ErrorIs(t, closed.AuthorizeNonpaid(ctx, c.OwnerID, 1, source, policy.Snapshot(), 3), actor.ErrForbidden)
	}
	otherSession := p.WithStaffSession("other", now.Add(-time.Minute), now.Add(time.Hour))
	require.ErrorIs(t, a.AuthorizeNonpaid(actor.WithContext(ctx, otherSession), c.OwnerID, 1, source, policy.Snapshot(), 3), actor.ErrForbidden)
	var wg sync.WaitGroup
	var successes atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a.AuthorizeNonpaid(ctx, c.OwnerID, 1, source, policy.Snapshot(), 3) == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, successes.Load())
}

func TestCanonicalOwnerSourcesSQLServingConsentReplayPreviewAndRBAC(t *testing.T) {
	f, user, recipient, offer := promoServingFixture(t, time.Now().UTC().Truncate(time.Microsecond))
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-source-pass"), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerID, moderatorID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('source-owner',$1,'admin') RETURNING id`, string(hash)).Scan(&ownerID))
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('source-mod',$1,'moderator') RETURNING id`, string(hash)).Scan(&moderatorID))
	owner := supportExistingStaffSecurityFixture(t, f, ownerID, "source-owner", "fixture-source-pass")
	mod := supportExistingStaffSecurityFixture(t, f, moderatorID, "source-mod", "fixture-source-pass")
	command := map[string]any{"command_id": uuid.NewString(), "user_id": recipient, "days": 3, "account_revision": 1, "reason": "fixture_owner_source"}
	encode := func() string { raw, e := json.Marshal(command); require.NoError(t, e); return string(raw) }
	require.Equal(t, 401, f.request("POST", "/api/admin/add_days", encode()).Code)
	require.Equal(t, 403, f.request("POST", "/api/admin/add_days", encode(), mod).Code)
	require.Equal(t, 409, f.request("POST", "/api/admin/add_days", encode(), owner).Code, "unpublished or unaccepted legal data must close grant")
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), user)
	w := f.request("POST", "/api/admin/add_days", encode(), owner)
	require.Equal(t, 200, w.Code, w.Body.String())
	var granted struct {
		PeriodID string `json:"period_id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &granted))
	require.NotEmpty(t, granted.PeriodID)
	var wg sync.WaitGroup
	codes := make(chan int, 4)
	body := encode()
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- f.request("POST", "/api/admin/add_days", body, owner).Code }()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		require.Equal(t, 200, code)
	}
	var periods, events, devices int
	var kind string
	var start, end time.Time
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1`, recipient).Scan(&periods))
	require.Equal(t, 1, periods)
	require.NoError(t, f.f.DB.QueryRow(`SELECT source_kind,base_devices+paid_devices,starts_at,ends_at FROM access_periods WHERE id=$1`, granted.PeriodID).Scan(&kind, &devices, &start, &end))
	require.Equal(t, "operator", kind)
	require.Equal(t, 3, devices)
	require.Equal(t, 72*time.Hour, end.Sub(start))
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM financial_events WHERE user_id=$1`, recipient).Scan(&events))
	require.Zero(t, events)
	command = map[string]any{"command_id": uuid.NewString(), "user_id": recipient, "period_id": granted.PeriodID, "days": -1, "account_revision": 1, "reason": "fixture_source_adjustment"}
	require.Equal(t, 409, f.request("POST", "/api/admin/add_days", encode(), owner).Code)
	command["preview_only"] = true
	w = f.request("POST", "/api/admin/add_days", encode(), owner)
	require.Equal(t, 200, w.Code, w.Body.String())
	var preview struct {
		ID string `json:"preview_id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &preview))
	require.NotEmpty(t, preview.ID)
	delete(command, "preview_only")
	command["preview_id"] = preview.ID
	for range 2 {
		w = f.request("POST", "/api/admin/add_days", encode(), owner)
		require.Equal(t, 200, w.Code, w.Body.String())
	}
	require.NoError(t, f.f.DB.QueryRow(`SELECT starts_at,ends_at FROM access_periods WHERE id=$1`, granted.PeriodID).Scan(&start, &end))
	require.Equal(t, 48*time.Hour, end.Sub(start))
	command = map[string]any{"command_id": uuid.NewString(), "user_id": recipient, "devices": 10, "account_revision": 1, "reason": "fixture_not_paid_allocation"}
	require.Equal(t, 409, f.request("POST", "/api/admin/set_devices", encode(), owner).Code)
	var paidRevision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT revision FROM users WHERE id=$1`, f.f.Owner).Scan(&paidRevision))
	command = map[string]any{"command_id": uuid.NewString(), "user_id": f.f.Owner, "period_id": f.f.Period, "days": -1, "account_revision": paidRevision, "reason": "fixture_paid_protected", "preview_only": true}
	require.Equal(t, 409, f.request("POST", "/api/admin/add_days", encode(), owner).Code, "paid source requires explicit resolution")
	_, err = f.f.DB.Exec(`UPDATE users SET access_state='disabled',disabled_reason='fixture_owner_source',revision=revision+1 WHERE id=$1`, recipient)
	require.NoError(t, err)
	command = map[string]any{"command_id": uuid.NewString(), "user_id": recipient, "days": 1, "account_revision": 2, "reason": "fixture_banned_recipient"}
	require.Equal(t, 409, f.request("POST", "/api/admin/add_days", encode(), owner).Code)
	_, err = f.f.DB.Exec(`UPDATE users SET access_state='enabled',disabled_reason=NULL,revision=revision+1 WHERE id=$1`, recipient)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO security_restrictions(operation_id,subject_kind,subject_id,revision,kind,payload_hash,restore_epoch,protection_state) SELECT $1,'user',$2,3,'ban',$3,restore_epoch,'pending' FROM security_recovery_state`, uuid.NewString(), recipient, strings.Repeat("a", 64))
	require.NoError(t, err)
	command["command_id"] = uuid.NewString()
	command["account_revision"] = 3
	require.Equal(t, 409, f.request("POST", "/api/admin/add_days", encode(), owner).Code, "pending ban cannot grant rights while the user row is still enabled")
	command = map[string]any{"command_id": uuid.NewString(), "user_id": recipient, "days": 1, "account_revision": 1, "reason": "fixture_revoked_owner"}
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE login='source-owner'`)
	require.NoError(t, err)
	require.Equal(t, 403, f.request("POST", "/api/admin/add_days", encode(), owner).Code)
}
