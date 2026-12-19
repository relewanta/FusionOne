package admin

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"net/http"
	"remnawave-fusion/internal/http/guideimage"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"strconv"
	"time"
)

var guideImageUploads = make(chan struct{}, service.GuideImageMaxConcurrentUploads)

func (h *Handler) HandleGuideImageUpload(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, 401, "Войдите в админку")
		return
	}
	if claims.Role != "admin" {
		httputil.RespondError(w, 403, "Загрузка доступна администратору")
		return
	}
	if h.services == nil || h.services.GuideImages == nil {
		httputil.RespondError(w, 503, "Загрузка временно недоступна")
		return
	}
	id, err := uuid.Parse(r.Header.Get("Idempotency-Key"))
	if err != nil || id == uuid.Nil {
		httputil.RespondError(w, 400, "Неверный идентификатор загрузки")
		return
	}
	if h.state != nil && !h.state.IncrementRateLimitContext(r.Context(), "guide_images:"+strconv.Itoa(claims.ID), 30, time.Minute) {
		w.Header().Set("Retry-After", "30")
		httputil.RespondError(w, 429, "Слишком много изображений. Повторите через минуту")
		return
	}
	select {
	case guideImageUploads <- struct{}{}:
		defer func() { <-guideImageUploads }()
	default:
		w.Header().Set("Retry-After", "3")
		httputil.RespondError(w, 429, "Загрузка занята. Повторите через несколько секунд")
		return
	}
	body := r.Body
	stopBodyClose := context.AfterFunc(r.Context(), func() { _ = body.Close() })
	defer stopBodyClose()
	r.Body = http.MaxBytesReader(w, r.Body, service.GuideImageInputLimit+(1<<20))
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	if err = r.ParseMultipartForm(1 << 20); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			httputil.RespondError(w, 413, "Изображение — до 20 МБ")
		} else {
			httputil.RespondError(w, 400, "Не удалось прочитать изображение")
		}
		return
	}
	if len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File["file"]) != 1 {
		httputil.RespondError(w, 400, "Отправьте одно изображение в поле file")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		httputil.RespondError(w, 400, "Выберите изображение")
		return
	}
	defer file.Close()
	if header.Size > service.GuideImageInputLimit {
		httputil.RespondError(w, 413, "Изображение — до 20 МБ")
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, service.GuideImageInputLimit+1))
	if err != nil {
		httputil.RespondError(w, 400, "Не удалось прочитать изображение")
		return
	}
	if len(data) > service.GuideImageInputLimit {
		httputil.RespondError(w, 413, "Изображение — до 20 МБ")
		return
	}
	result, err := h.services.GuideImages.UploadOwner(r.Context(), id.String(), claims.ID, data)
	if err != nil {
		if ownerMutationDenied(w, err) {
			return
		}
		switch {
		case errors.Is(err, service.ErrGuideImageInvalid):
			httputil.RespondError(w, 400, err.Error())
		case errors.Is(err, service.ErrGuideImageBusy):
			w.Header().Set("Retry-After", "3")
			httputil.RespondError(w, 429, err.Error())
		case errors.Is(err, repository.ErrGuideImageUnavailable):
			httputil.RespondError(w, 409, "Это изображение уже удалено. Выберите файл заново.")
		case errors.Is(err, service.ErrGuideImageConflict), errors.Is(err, repository.ErrOwnerOperationConflict):
			httputil.RespondError(w, 409, err.Error())
		case errors.Is(err, repository.ErrGuideImageQuota):
			httputil.RespondError(w, 409, "Хранилище изображений инструкций заполнено (512 МБ или 2000 файлов)")
		default:
			slog.Error("Guide image upload failed", "image_id", id.String(), "error", err)
			httputil.RespondError(w, 503, "Не удалось сохранить изображение. Повторите загрузку")
		}
		return
	}
	setAuditSubject(r, result.ID)
	httputil.RespondJSON(w, 200, map[string]interface{}{"image": result, "url": result.URL()})
}

func (h *Handler) HandleGuideImagesList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, 401, "Войдите в админку")
		return
	}
	if claims.Role != "admin" {
		httputil.RespondError(w, 403, "Библиотека доступна администратору")
		return
	}
	items, err := h.repo.ListGuideImages(r.Context())
	if err != nil {
		slog.Error("List guide images failed", "error", err)
		httputil.RespondError(w, 503, "Не удалось загрузить изображения. Повторите попытку.")
		return
	}
	var bytes int64
	for _, item := range items {
		bytes += item.Size
	}
	httputil.RespondJSON(w, 200, map[string]any{"images": items, "bytes": bytes, "limit_bytes": repository.GuideImageStorageLimit, "limit_count": 2000})
}

func (h *Handler) HandleGuideImageDelete(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, 401, "Войдите в админку")
		return
	}
	if claims.Role != "admin" {
		httputil.RespondError(w, 403, "Удаление доступно администратору")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		httputil.RespondError(w, 400, "Неверный идентификатор изображения")
		return
	}
	if !requireOwnerRevision(w, deleteOwnerRevision(r)) {
		return
	}
	if h.services == nil || h.services.GuideImages == nil {
		httputil.RespondError(w, 503, "Хранилище временно недоступно")
		return
	}
	if err = h.services.GuideImages.DeleteOwner(r.Context(), id.String(), deleteOwnerRevision(r)); err != nil {
		if ownerMutationDenied(w, err) {
			return
		}
		switch {
		case errors.Is(err, repository.ErrOwnerOperationConflict):
			httputil.RespondError(w, 409, "Изображение изменилось. Обновите список перед повтором.")
		case errors.Is(err, sql.ErrNoRows):
			httputil.RespondError(w, 404, "Изображение не найдено")
		case errors.Is(err, repository.ErrGuideImageInUse):
			httputil.RespondError(w, 409, "Изображение используется в сохранённой инструкции. Уберите его из всех статей и черновиков, сохраните конфигурацию и повторите удаление.")
		default:
			slog.Error("Delete guide image failed", "image_id", id.String(), "error", err)
			httputil.RespondError(w, 503, "Не удалось подтвердить удаление. Нажмите «Обновить список» и повторите удаление; файл не потеряется из списка до подтверждения.")
		}
		return
	}
	setAuditSubject(r, id.String())
	httputil.RespondJSON(w, 200, map[string]bool{"success": true})
}
func (h *Handler) HandleGuideImagePreview(w http.ResponseWriter, r *http.Request) {
	claims := middleware.GetAdminClaims(r.Context())
	if claims == nil {
		httputil.RespondError(w, 401, "Войдите в админку")
		return
	}
	if claims.Role != "admin" {
		httputil.RespondError(w, 403, "Недостаточно прав")
		return
	}
	if h.services == nil {
		httputil.RespondError(w, 503, "Изображение временно недоступно")
		return
	}
	guideimage.Serve(w, r, h.repo, h.services.GuideImages, true)
}
