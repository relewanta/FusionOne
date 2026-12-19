package web

import (
	"net/http"
	"remnawave-fusion/internal/http/guideimage"
	"remnawave-fusion/internal/httputil"
)

func (h *Handler) HandleGuideImage(w http.ResponseWriter, r *http.Request) {
	if h.services == nil {
		httputil.RespondError(w, 503, "Изображение временно недоступно")
		return
	}
	guideimage.Serve(w, r, h.repo, h.services.GuideImages, false)
}
