package v1candidate

import (
	"context"
	"encoding/json"
)

// This is LOCAL dispatch fencing, not proof of remote termination. A successful
// CAS is durable BEFORE entering the transport. A crash at either side of that
// boundary stays unknown and can only be resolved, never written again. The
// native driver still MUST exclude delayed execution before issuing a terminal
// receipt; neither this CAS nor a lease timeout establishes server quiescence.
func (d *RestoreVPNDriver) authorizeDispatch(ctx context.Context, s VPNWriteScope, resolve bool) error {
	if !validCatalogID(s.AttemptID) || !validCatalogID(s.IdentityID) || !validCatalogID(s.OwnerID) || !validCatalogID(s.LeaseToken) || !validCatalogID(s.RestoreEpoch) || s.IdentityEpoch <= 0 || s.Generation <= 0 || s.snapshotHash == "" || decreaseHash(s.Desired) != s.snapshotHash || s.Desired.OwnerID != s.OwnerID || s.Desired.IdentityEpoch != s.IdentityEpoch || s.Desired.RestoreEpoch != s.RestoreEpoch || s.resolution != resolve {
		return ErrVPNStale
	}
	raw, err := json.Marshal(s.Desired)
	if err != nil {
		return ErrVPNStale
	}
	args := []any{s.AttemptID, s.IdentityID, s.OwnerID, s.LeaseToken, s.RestoreEpoch, s.IdentityEpoch, s.Generation, string(raw), d.now()}
	const scope = `a.id=$1 AND a.identity_id=$2 AND r.id=a.identity_id AND r.user_id=$3
 AND p.identity_id=r.id AND p.last_attempt_id=a.id AND p.lease_token=$4 AND p.lease_until>$9
 AND a.restore_epoch=$5 AND a.identity_epoch=$6 AND a.generation=$7 AND a.desired=$8::jsonb`
	if resolve {
		var allowed bool
		err = d.source.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vpn_write_attempts a,vpn_projection p,remote_identities r WHERE `+scope+` AND a.phase IN ('inflight','unknown'))`, args...).Scan(&allowed)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrVPNStale
		}
		return nil
	}
	// Retired identities may require a current disabled target, so do not demand
	// state=current. Identity epoch and the ENTIRE latest desired state must match.
	// An enable also rechecks restrictive source facts in this same durable CAS:
	// a stale projection is not authority after ban/revision/expiry, registry
	// changes or credential retirement. Registry row revisions are monotone and
	// tombstones cannot be deleted: their sum fences any changed registry snapshot.
	// This still does not fence a request already accepted by the remote server.
	result, err := d.source.db.ExecContext(ctx, `UPDATE vpn_write_attempts a SET phase='unknown'
 FROM vpn_projection p,remote_identities r WHERE `+scope+`
 AND a.phase='inflight' AND p.phase='inflight' AND r.epoch=$6
 AND p.desired_generation=$7 AND p.desired=a.desired
 AND r.remote_ref=$8::jsonb->>'remote_ref' AND r.mode=$8::jsonb->>'mode'
 AND (NOT (($8::jsonb->'native'->>'enabled')::boolean) OR (
  r.state='current'
  AND ($8::jsonb->'native'->>'expiry')::timestamptz>$9
  AND EXISTS(SELECT 1 FROM users u WHERE u.id=r.user_id AND u.access_state='enabled' AND u.revision=($8::jsonb->>'account_revision')::bigint)
  AND NOT EXISTS(SELECT 1 FROM security_restrictions b WHERE
   (b.subject_kind='user' AND b.subject_id=r.user_id::text AND b.kind='ban')
   OR (b.subject_kind='remote_identity' AND b.subject_id=r.id::text AND b.kind='vpn_retire'))
  AND NOT EXISTS(SELECT 1 FROM admin_audit rev WHERE rev.action='credential_revoke_requested'
   AND rev.safe_diff->>'owner_id'=r.user_id::text
   AND (COALESCE(jsonb_typeof(rev.safe_diff->'identities'),'')<>'array'
    OR rev.safe_diff->'identities' @> jsonb_build_array(jsonb_build_object('id',r.id::text))))
  AND COALESCE((SELECT SUM(dev.revision) FROM registered_devices dev WHERE dev.user_id=r.user_id),0)=($8::jsonb->>'registry_revision')::bigint
  AND (SELECT count(*) FROM registered_devices dev WHERE dev.user_id=r.user_id AND dev.state='registered')<=($8::jsonb->>'common_devices')::bigint
  AND NOT EXISTS(SELECT 1 FROM registered_devices dev WHERE dev.user_id=r.user_id AND dev.state='registered' AND dev.slot_no>($8::jsonb->>'common_devices')::bigint)
 ))`, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrVPNStale
	}
	return nil
}
