package r1profile

import (
	"io"
	"net/http"

	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
)

func (s *CanonicalIngress) rotateSubscription(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetUserClaims(r.Context())
	if claims == nil || s.subscription == nil {
		httputil.RespondError(w, 503, "subscription_feed_unavailable")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512))
	var request struct {
		Confirm bool `json:"confirm"`
	}
	if err != nil || decodeRuntimeJSON(string(raw), &request) != nil || !request.Confirm {
		httputil.RespondError(w, http.StatusBadRequest, "confirmation_required")
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: claims.UserID.String()})
	if _, err = s.subscription.RotateURL(ctx, claims.UserID, claims.RestoreEpoch); err != nil {
		unavailable(w)
		return
	}
	httputil.RespondJSON(w, http.StatusOK, map[string]bool{"success": true})
}
