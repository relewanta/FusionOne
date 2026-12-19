package v1candidate

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
)

func TestBypassPublicationSQLRequiresCurrentSeparatedInbounds(t *testing.T) {
	db, publisher, _, owner, _ := publicationFixture(t)
	exec(t, db, `UPDATE bypass_admin_config SET enabled=true WHERE singleton`)
	squad := id(30020)
	exec(t, db, `INSERT INTO bypass_packages(id,bytes,price_minor,currency,sale_state,revision,rounding_policy,psp_minimum_minor,squad_uuids) VALUES($1,10000000000,1000,'RUB','draft',1,'half_up',100,$2)`, id(30021), `["`+squad+`"]`)
	command := BypassPublicationCommand{ID: id(30022), PackageID: id(30021), Reason: "owner_bypass_publication", ExpectedRevision: 1}
	moderator := actor.WithContext(owner, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "moderator", Role: "moderator"})
	require.Error(t, publisher.PublishBypass(moderator, command))
	require.ErrorIs(t, publisher.PublishBypass(owner, command), ErrInboundUnsafe)
	bypassHash := decreaseHash([]uuid.UUID{uuid.MustParse(squad)})
	exec(t, db, `UPDATE inbound_guard_state SET bypass_hash=$1`, bypassHash)
	exec(t, db, `UPDATE inbound_policy_checks SET bypass_hash=$1,state='unknown'`, bypassHash)
	require.ErrorIs(t, publisher.PublishBypass(owner, command), ErrInboundUnsafe)
	exec(t, db, `UPDATE inbound_policy_checks SET state='clear'`)
	require.NoError(t, publisher.PublishBypass(owner, command))
	require.NoError(t, publisher.PublishBypass(owner, command))
	var state string
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT sale_state,revision FROM bypass_packages WHERE id=$1`, command.PackageID).Scan(&state, &revision))
	require.Equal(t, "available", state)
	require.EqualValues(t, 2, revision)
	changed := command
	changed.Reason = "other_reason"
	require.ErrorIs(t, publisher.PublishBypass(owner, changed), ErrResolutionConflict)
}
