package v1candidate

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Read the exact canonical registry for an already durably authorized callback.
// Returned hashes contain no raw HWID. No transaction spans Panel I/O; monotone
// registry revisions and the existing dispatch/restore guard remain authoritative.
func ActiveNativeHWIDHashes(ctx context.Context, db *sql.DB, s VPNWriteScope, now time.Time) ([]string, error) {
	if db == nil || s.snapshotHash == "" || decreaseHash(s.Desired) != s.snapshotHash {
		return nil, ErrVPNStale
	}
	desired, generation, phase := s.Desired, s.Generation, "inflight"
	if s.resolution {
		desired, generation, phase = s.CurrentDesired, s.CurrentGeneration, "unknown"
	}
	if !desired.Native.Enabled || desired.CommonDevices < 3 || desired.CommonDevices > 10 {
		return nil, ErrVPNStale
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(desired)
	if err != nil {
		return nil, ErrVPNStale
	}
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM vpn_write_attempts a JOIN vpn_projection p ON p.last_attempt_id=a.id
 JOIN remote_identities r ON r.id=a.identity_id CROSS JOIN security_recovery_state e
 WHERE a.id=$1 AND r.id=$2 AND r.user_id=$3 AND p.lease_token=$4 AND p.lease_until>$9
 AND a.restore_epoch=$5 AND r.epoch=$6 AND a.identity_epoch=$6 AND a.generation=$7
 AND p.desired_generation=$10 AND p.desired=$8::jsonb AND a.phase='unknown' AND p.phase=$11
 AND r.state='current' AND r.remote_ref=$8::jsonb->>'remote_ref' AND r.mode=$8::jsonb->>'mode'
 AND e.restore_epoch=$5 AND NOT e.recovery_hold)`, s.AttemptID, s.IdentityID, s.OwnerID, s.LeaseToken, s.RestoreEpoch, s.IdentityEpoch, s.Generation, string(raw), now, generation, phase).Scan(&current)
	if err != nil {
		return nil, err
	}
	if !current {
		return nil, ErrVPNStale
	}
	registry, err := deviceRegistry(ctx, tx, s.OwnerID)
	if err != nil {
		return nil, err
	}
	if registry.Revision != desired.RegistryRevision || registry.Hash != desired.RegistryHash {
		return nil, ErrVPNStale
	}
	hashes := []string{}
	for _, entry := range registry.Entries {
		if entry.State == "registered" {
			if !validFeedHWIDHash(entry.HWIDHash) || entry.Slot > desired.CommonDevices {
				return nil, ErrDeviceRegistry
			}
			hashes = append(hashes, entry.HWIDHash)
		}
	}
	if int64(len(hashes)) > desired.CommonDevices {
		return nil, ErrDeviceCapacity
	}
	return hashes, tx.Commit()
}
