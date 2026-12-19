package guideimage

import (
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

func Serve(w http.ResponseWriter, r *http.Request, repo *repository.Repository, images *service.GuideImagesService, preview bool) {
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		http.NotFound(w, r)
		return
	}
	key := id.String()
	if !preview {
		published, err := repo.GuideImagePublished(r.Context(), key)
		if err != nil {
			httputil.RespondError(w, 503, "Изображение временно недоступно")
			return
		}
		if !published {
			http.NotFound(w, r)
			return
		}
	}
	record, err := repo.GetGuideImage(r.Context(), key)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && record.DeleteRequestedAt.Valid) {
		http.NotFound(w, r)
		return
	}
	if err != nil || images == nil {
		httputil.RespondError(w, 503, "Изображение временно недоступно")
		return
	}
	if record.Mime != "image/jpeg" && record.Mime != "image/png" {
		http.NotFound(w, r)
		return
	}
	content, err := images.Open(r.Context(), record)
	if err != nil {
		httputil.RespondError(w, 503, "Изображение временно недоступно")
		return
	}
	defer content.Close()
	w.Header().Set("Content-Type", record.Mime)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
	http.ServeContent(w, r, "image", record.CreatedAt, content)
}
