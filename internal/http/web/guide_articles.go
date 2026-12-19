package web

import (
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
)

// Public projections deliberately exclude drafts and keep full article bodies out of app config.
func (h *Handler) HandleGuideArticles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	slug := r.PathValue("slug")
	if slug != "" && !repository.ValidGuideSlug(slug) {
		httputil.RespondError(w, 404, "Инструкция не найдена")
		return
	}
	settings, err := repository.LoadSettings(r.Context(), h.repo.Settings, h.cfg)
	if err != nil {
		httputil.RespondError(w, 503, "Инструкции временно недоступны")
		return
	}
	if slug != "" {
		for _, article := range settings.GuideArticles {
			if article.Published && article.Slug == slug {
				httputil.RespondJSON(w, 200, article)
				return
			}
		}
		httputil.RespondError(w, 404, "Инструкция не найдена")
		return
	}
	articles := []map[string]string{}
	for _, a := range settings.GuideArticles {
		if a.Published {
			articles = append(articles, map[string]string{"slug": a.Slug, "title": a.Title, "summary": a.Summary, "category": a.Category})
		}
	}
	httputil.RespondJSON(w, 200, map[string]interface{}{"app_name": settings.AppName, "articles": articles})
}
