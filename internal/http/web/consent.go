package web

import (
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
)

// RequireAgreements protects actions independently of route/UI navigation.
func (h *Handler) RequireAgreements(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
		if err != nil {
			httputil.RespondError(w, 401, "Unauthorized")
			return
		}
		st, err := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
		if err != nil {
			httputil.RespondError(w, 503, "Условия временно недоступны")
			return
		}
		accepted, err := h.repo.HasLegalAcceptance(r.Context(), id, st.LegalVersion())
		if err != nil {
			httputil.RespondError(w, 503, "Не удалось проверить условия")
			return
		}
		if !accepted {
			httputil.RespondJSON(w, 403, map[string]string{"error": "Перед продолжением ознакомьтесь с документами и примите условия", "code": "agreements_required"})
			return
		}
		next(w, r)
	}
}
