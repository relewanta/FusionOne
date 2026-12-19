package r1profile

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
)

// Registry ownership is a commercial operation. The configured worker may
// enforce the shared registry; only the token-resolved feed context may admit
// a new subscription-level HWID claim. This is not physical/copy protection.
type canonicalDeviceOwner struct{ feed bool }

func (canonicalDeviceOwner) VerifyDeviceOwner(ctx context.Context, owner string, revision int64) error {
	if revision <= 0 {
		return actor.ErrForbidden
	}
	return actor.FromContext(ctx).Authorize(actor.Self, owner)
}
func (a canonicalDeviceOwner) VerifyDeviceEnforcement(ctx context.Context, s v1candidate.DeviceEnforcementScope) error {
	if !a.feed || s.OwnerID == "" || s.RestoreEpoch == "" || s.CommonCap < 3 || s.CommonCap > 10 {
		return v1candidate.ErrDeviceAdmission
	}
	counts := map[string]int{}
	for _, i := range s.Identities {
		if i.State == "current" {
			if i.Epoch <= 0 || (i.Mode != "ordinary" && i.Mode != "bypass") {
				return v1candidate.ErrDeviceAdmission
			}
			counts[i.Mode]++
		}
	}
	if counts["ordinary"] != 1 || counts["bypass"] != 1 {
		return v1candidate.ErrDeviceAdmission
	}
	return nil
}
func (a canonicalDeviceOwner) VerifyDeviceRequest(ctx context.Context, s v1candidate.DeviceEnforcementScope, r v1candidate.DeviceAdmissionRequest) error {
	if ctx.Value(feedAdmissionKey{}) != true || a.VerifyDeviceEnforcement(ctx, s) != nil || r.OwnerID != s.OwnerID || r.RestoreEpoch != s.RestoreEpoch || r.ExpectedRegistryRevision != s.Registry.Revision || r.Reference != "r1_subscription_hwid" {
		return v1candidate.ErrDeviceAdmission
	}
	for _, i := range s.Identities {
		if i.State == "current" && i.ID == r.IdentityID && i.Epoch == r.IdentityEpoch {
			return nil
		}
	}
	return v1candidate.ErrDeviceAdmission
}

type canonicalOwnerReadAuthority struct{}

type canonicalCredentialAuthority struct{}

func (canonicalCredentialAuthority) AuthorizeCredentialRevoke(ctx context.Context, tx *sql.Tx, p actor.Principal, _ string, now time.Time) error {
	return (canonicalOwnerReadAuthority{}).AuthorizeSales(ctx, tx, p, now)
}

func (canonicalOwnerReadAuthority) AuthorizeResolution(ctx context.Context, tx *sql.Tx, p actor.Principal, now time.Time) error {
	return (canonicalOwnerReadAuthority{}).AuthorizeSales(ctx, tx, p, now)
}

type RefundEvidenceResolver interface {
	VerifyRefund(context.Context, v1candidate.AttemptRecord, string) (v1candidate.RefundFact, error)
}

type canonicalRefundAuthority struct{ evidence RefundEvidenceResolver }

func (canonicalRefundAuthority) AuthorizeRefund(ctx context.Context, tx *sql.Tx, p actor.Principal, now time.Time) error {
	return (canonicalOwnerReadAuthority{}).AuthorizeSales(ctx, tx, p, now)
}

func (a canonicalRefundAuthority) VerifyRefund(ctx context.Context, attempt v1candidate.AttemptRecord, reference string) (v1candidate.RefundFact, error) {
	if a.evidence == nil {
		return v1candidate.RefundFact{}, v1candidate.ErrRefundProof
	}
	return a.evidence.VerifyRefund(ctx, attempt, reference)
}

func (canonicalOwnerReadAuthority) AuthorizeSales(ctx context.Context, tx *sql.Tx, p actor.Principal, _ time.Time) error {
	if p.Authorize(actor.Owner, "") != nil {
		return actor.ErrForbidden
	}
	return repository.AuthorizeOwnerTransaction(ctx, tx)
}
func (canonicalOwnerReadAuthority) VerifySalesResume(context.Context, *sql.Tx, string, time.Time) error {
	return v1candidate.ErrSalesConfiguration
}

func (s *CanonicalIngress) businessStaff(next http.HandlerFunc) http.HandlerFunc {
	return s.staffRequest(next, true)
}
func (s *CanonicalIngress) staffRequest(next http.HandlerFunc, owner bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.staff(w, r, owner)
		if !ok {
			return
		}
		cookie, err := r.Cookie("admin_token")
		credential := ""
		if err == nil && cookie.Value != "" {
			credential = cookie.Value
		} else {
			var service bool
			credential, _, service = middleware.AdminServiceBearerClaims(r, s.c.Config, s.c.Config.JWTAdminSecret)
			if !service {
				unauthorized(w)
				return
			}
		}
		if credential == "" {
			unauthorized(w)
			return
		}
		policy, err := s.policy(r.Context())
		if err != nil {
			unavailable(w)
			return
		}
		claims, err := policy.ValidateAdmin(credential, s.c.Config.JWTAdminSecret, s.c.Now())
		if err != nil {
			unauthorized(w)
			return
		}
		p := actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(a.ID), Role: a.Role}.WithStaffSession(repository.SessionTokenDigest(credential), claims.SessionIssuedAt(), claims.ExpiresAt.Time)
		ctx := actor.WithContext(r.Context(), p)
		ctx = context.WithValue(ctx, middleware.ClaimsContextKey, claims)
		ctx = context.WithValue(ctx, canonicalStaffSubjectKey{}, repository.AdminSecuritySubject(a))
		next(w, r.WithContext(ctx))
	}
}
