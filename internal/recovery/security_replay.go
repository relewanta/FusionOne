package recovery

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"sort"
)

type SecurityObject struct {
	OperationID string `json:"operation_id"`
	CipherHash  string `json:"cipher_hash"`
}

// SecurityRecoveryOwner MUST authenticate the offline/host owner independently
// of restored admin_users, and review completeness + trusted external provenance
// of this EXACT inventory for the fresh epoch. Encryption alone authenticates
// neither issuer nor inventory completeness. No runtime JWT/role fallback exists.
type SecurityRecoveryOwner interface {
	VerifyCompleteSecurityInventory(context.Context, string, string) error
}

// Sink keeps recovery held throughout; ApplyRestriction must be idempotent by
// OperationID, bind the fresh epoch, enforce stable mapping/revision/tombstones,
// and only restrict. There is deliberately no release/grant/unban method.
type SecurityReplaySink interface {
	HoldSecurityRecovery(context.Context, string) error
	ApplyRestriction(context.Context, string, SecurityIntent) error
}

func SecurityInventoryHash(objects []SecurityObject) (string, error) {
	if len(objects) > 4096 {
		return "", ErrInvalid
	}
	ordered := append([]SecurityObject(nil), objects...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].OperationID < ordered[j].OperationID })
	for i, o := range ordered {
		if !canonicalUUID(o.OperationID) || !validHash(o.CipherHash) || (i > 0 && ordered[i-1].OperationID == o.OperationID) {
			return "", ErrInvalid
		}
	}
	raw, err := json.Marshal(ordered)
	if err != nil {
		return "", ErrInvalid
	}
	return digest(raw), nil
}

// ReplaySecurity is OFFLINE ONLY. A real restore private key is never obtained
// by runtime assembly. The caller supplies separately controlled owner custody.
// Validate the whole inventory before applying any event; unknown/corrupt events
// or incomplete inventory leave recovery held. Success still does not open API,
// reconcile or sales. Financial/MFA/healthy VPN state is outside this interface.
func ReplaySecurity(ctx context.Context, epoch string, inventory []SecurityObject, envelopes []Envelope, key *rsa.PrivateKey, owner SecurityRecoveryOwner, sink SecurityReplaySink) error {
	if !canonicalUUID(epoch) || nilSecurityPort(owner) || nilSecurityPort(sink) {
		return ErrPolicyRequired
	}
	if err := sink.HoldSecurityRecovery(ctx, epoch); err != nil {
		return err
	}
	hash, err := SecurityInventoryHash(inventory)
	if err != nil || len(envelopes) != len(inventory) || key == nil {
		return ErrInvalid
	}
	if err = owner.VerifyCompleteSecurityInventory(ctx, epoch, hash); err != nil {
		return err
	}
	expected := make(map[string]string, len(inventory))
	for _, entry := range inventory {
		expected[entry.OperationID] = entry.CipherHash
	}
	events := make([]SecurityIntent, 0, len(envelopes))
	for _, e := range envelopes {
		b := e.Binding()
		if b.Stage != "security_intent" || expected[b.OrderID] == "" || expected[b.OrderID] != e.CipherHash() {
			return ErrInvalid
		}
		raw, err := OpenUnverified(key, e)
		if err != nil {
			return err
		}
		var s SecurityIntent
		if strictRecoveryJSON(raw, &s) != nil || !s.valid() || s.binding() != b {
			return ErrInvalid
		}
		delete(expected, b.OrderID)
		events = append(events, s)
	}
	if len(expected) != 0 {
		return ErrInvalid
	}
	// Stable, reproducible order; every tombstone remains, including old revisions.
	// Sink must merge restrictions monotonically, never last-write-wins unban.
	sort.Slice(events, func(i, j int) bool {
		if events[i].Revision != events[j].Revision {
			return events[i].Revision < events[j].Revision
		}
		return events[i].OperationID < events[j].OperationID
	})
	for _, s := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := sink.ApplyRestriction(ctx, epoch, s); err != nil {
			return err
		}
	}
	return nil
}
