package r1profile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
)

type canonicalPromoSessionKey struct{}
type canonicalPromoSession struct {
	owner, fingerprint, epoch string
	issued, expires           time.Time
	grant                     *canonicalPromoGrantPermit
}
type canonicalPromoAuthority struct{ now func() time.Time }

// Only the authenticated serving adapter supplies this private proof. Recheck
// account/revision/restrictions/session/epoch in the grant transaction; PromoStore
// additionally enforces consent, stock, eligibility, immutable terms and policy.
// Nonpaid grants retain allocator authority: nil can NEVER become free access.
func (a canonicalPromoAuthority) AuthorizePromo(ctx context.Context, tx *sql.Tx, p actor.Principal, owner string, rev int64, code string) error {
	if a.now == nil {
		return actor.ErrForbidden
	}
	proof, ok := ctx.Value(canonicalPromoSessionKey{}).(canonicalPromoSession)
	now := a.now()
	if !ok || p.Authorize(actor.Self, owner) != nil || p.Channel != actor.HTTP || proof.owner != owner || proof.fingerprint == "" || proof.epoch == "" || proof.issued.IsZero() || proof.issued.After(now) || !proof.expires.After(now) || rev < 1 {
		return actor.ErrForbidden
	}
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM users WHERE id=$1::uuid AND revision=$2 AND access_state='enabled')
 AND EXISTS(SELECT 1 FROM security_recovery_state WHERE singleton AND restore_epoch=$3::uuid AND NOT recovery_hold)
 AND NOT EXISTS(SELECT 1 FROM security_restrictions WHERE subject_kind='user' AND subject_id=$1::text AND kind IN ('role_remove','ban','auth_revision','password_change'))
 AND NOT EXISTS(SELECT 1 FROM revoked_sessions WHERE token_hash=$4 AND expires_at>$6)
 AND NOT EXISTS(SELECT 1 FROM session_barriers WHERE kind='user' AND subject=$1::text AND not_before>=$5)`, owner, rev, proof.epoch, proof.fingerprint, proof.issued, now).Scan(&allowed)
	if err != nil || !allowed {
		return actor.ErrForbidden
	}
	// Existing grants are replayed from their immutable receipt. A changed
	// definition cannot authorize a second source or rewrite an earned period.
	var replay bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM promo_grants WHERE user_id=$1 AND code=$2)`, owner, code).Scan(&replay); err != nil {
		return err
	}
	if replay || proof.grant == nil {
		return nil
	}
	var kind string
	var reward, maximum int64
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT kind,reward,max_uses,terms FROM promo_definitions WHERE code=$1 FOR UPDATE`, code).Scan(&kind, &reward, &maximum, &raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if kind != "days" || reward <= 0 || maximum <= 0 {
		return nil
	}
	var terms struct {
		TariffIDs []string              `json:"tariff_ids"`
		DayPolicy *catalog.ServerPolicy `json:"day_policy,omitempty"`
	}
	if decodeRuntimeJSON(string(raw), &terms) != nil || terms.DayPolicy == nil {
		return nil
	}
	policy, err := catalog.NewPolicy(*terms.DayPolicy)
	if err != nil {
		return nil
	}
	// Exact derivation used by PromoStore: permission is limited to this source.
	ref := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:promo-grant:"+owner+":"+code)).String()
	*proof.grant = canonicalPromoGrantPermit{ref: ref, policy: policy.Hash(), revision: rev, days: reward}
	return nil
}

func (s *CanonicalIngress) redeemPromo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetUserClaims(r.Context())
	cookie, err := r.Cookie("user_token")
	if claims == nil || claims.ExpiresAt == nil || err != nil || s.promos == nil {
		unauthorized(w)
		return
	}
	owner := claims.UserID
	ip := sha256.Sum256([]byte(httputil.GetRealIP(r)))
	if !s.rate(r, "promo-user:"+owner.String(), 5, time.Minute) || !s.rate(r, "promo-ip:"+hex.EncodeToString(ip[:]), 10, time.Minute) {
		httputil.RespondError(w, 429, "Слишком много попыток. Подождите минуту.")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if e != nil || recovery.ValidateJSONStructure(raw) != nil {
		httputil.RespondError(w, 400, "invalid_promo_request")
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		httputil.RespondError(w, 400, "invalid_promo_request")
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	ctx = context.WithValue(ctx, canonicalPromoSessionKey{}, canonicalPromoSession{owner: owner.String(), fingerprint: repository.SessionTokenDigest(cookie.Value), epoch: claims.RestoreEpoch, issued: claims.SessionIssuedAt(), expires: claims.ExpiresAt.Time, grant: &canonicalPromoGrantPermit{}})
	result, _, err := s.promos.ActivatePromo(ctx, owner, req.Code)
	if err != nil {
		switch {
		case errors.Is(err, v1candidate.ErrConsentRequired), errors.Is(err, v1candidate.ErrLegalRevision):
			httputil.RespondError(w, 409, "current_legal_consent_required")
		case errors.Is(err, auth.ErrRestoreSession):
			unauthorized(w)
		case errors.Is(err, actor.ErrForbidden):
			httputil.RespondError(w, 403, "promo_unavailable")
		default:
			httputil.RespondError(w, 400, "promo_unavailable")
		}
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "type": result.Type, "value": result.Value, "grant_ref": result.GrantRef})
}
