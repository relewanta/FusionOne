package recovery

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"time"
)

// SecurityOwnerReview is signed OFFLINE by the independently held recovery
// owner key. Trust root comes from host configuration, never restored SQL.
type SecurityOwnerReview struct {
	Version       int       `json:"version"`
	Epoch         string    `json:"epoch"`
	InventoryHash string    `json:"inventory_hash"`
	CustodyRef    string    `json:"custody_ref"`
	ReviewedAt    time.Time `json:"reviewed_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

func (r SecurityOwnerReview) SigningBytes() ([]byte, error) {
	if r.Version != 1 || !canonicalUUID(r.Epoch) || !validHash(r.InventoryHash) || !boundedSecurityText(r.CustodyRef, 256) || r.ReviewedAt.IsZero() || !r.ExpiresAt.After(r.ReviewedAt) {
		return nil, ErrPolicyRequired
	}
	raw, _ := json.Marshal(r)
	return append([]byte("fusion:security-owner-review:v1\n"), raw...), nil
}

type OfflineSecurityOwner struct {
	review SecurityOwnerReview
	now    func() time.Time
}

func NewOfflineSecurityOwner(trusted ed25519.PublicKey, raw, signature []byte, now func() time.Time) (*OfflineSecurityOwner, error) {
	if len(trusted) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || now == nil || len(raw) > 4096 {
		return nil, ErrPolicyRequired
	}
	var review SecurityOwnerReview
	if strictRecoveryJSON(raw, &review) != nil {
		return nil, ErrPolicyRequired
	}
	message, err := review.SigningBytes()
	if err != nil || !ed25519.Verify(trusted, message, signature) {
		return nil, ErrPolicyRequired
	}
	return &OfflineSecurityOwner{review, now}, nil
}
func (o *OfflineSecurityOwner) VerifyCompleteSecurityInventory(ctx context.Context, epoch, hash string) error {
	if o == nil || o.now == nil || ctx.Err() != nil {
		return ErrPolicyRequired
	}
	at := o.now()
	if at.IsZero() || at.Before(o.review.ReviewedAt) || !at.Before(o.review.ExpiresAt) || epoch != o.review.Epoch || hash != o.review.InventoryHash {
		return ErrPolicyRequired
	}
	return nil
}
