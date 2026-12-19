package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"math"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/storage"
	"strconv"
	"sync"
	"time"
)

const GuideImageInputLimit = 20 << 20

var ErrGuideImageInvalid = errors.New("Выберите JPG или PNG до 20 МБ, не более 24 мегапикселей и 20 000 пикселей по стороне")
var ErrGuideImageBusy = errors.New("Обработка изображений занята. Повторите через несколько секунд")
var ErrGuideImageConflict = errors.New("Этот запрос уже использован для другого изображения")
var guideImageSlot = make(chan struct{}, 1)

const (
	GuideImageMaxConcurrentUploads = 4
	guideImageMaxInFlightBytes     = 32 << 20
)

type guideImageAdmission struct {
	mu       sync.Mutex
	requests int
	bytes    int
}

func (a *guideImageAdmission) acquire(size int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if size < 1 || a.requests >= GuideImageMaxConcurrentUploads || a.bytes+size > guideImageMaxInFlightBytes {
		return false
	}
	a.requests++
	a.bytes += size
	return true
}

func (a *guideImageAdmission) release(size int) {
	a.mu.Lock()
	a.requests--
	a.bytes -= size
	a.mu.Unlock()
}

var guideImageAdmissions guideImageAdmission

type GuideImagesService struct {
	repo    *repository.Repository
	storage *storage.Manager
}

func NewGuideImagesService(repo *repository.Repository, manager *storage.Manager) *GuideImagesService {
	return &GuideImagesService{repo: repo, storage: manager}
}

func (s *GuideImagesService) Upload(ctx context.Context, id string, adminID int, data []byte) (*repository.GuideImage, error) {
	return s.upload(ctx, id, adminID, data, false)
}
func (s *GuideImagesService) UploadOwner(ctx context.Context, id string, adminID int, data []byte) (*repository.GuideImage, error) {
	p := actor.FromContext(ctx)
	if p.ID != strconv.Itoa(adminID) || p.Authorize(actor.Owner, "") != nil {
		return nil, actor.ErrForbidden
	}
	return s.upload(ctx, id, adminID, data, true)
}
func (s *GuideImagesService) upload(ctx context.Context, id string, adminID int, data []byte, owner bool) (*repository.GuideImage, error) {
	accept := func(asset *repository.GuideImage) (*repository.GuideImage, error) {
		if owner {
			return s.repo.OwnerGuideReplay(ctx, asset.ID, asset.RequestHash, adminID)
		}
		return asset, nil
	}

	if len(data) == 0 || len(data) > GuideImageInputLimit {
		return nil, ErrGuideImageInvalid
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	existing, err := s.repo.GetGuideImage(ctx, id)
	if err == nil {
		if existing.DeleteRequestedAt.Valid {
			return nil, repository.ErrGuideImageUnavailable
		}
		if existing.RequestHash != hash || existing.CreatedBy != adminID {
			return nil, ErrGuideImageConflict
		}
		return accept(existing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if !guideImageAdmissions.acquire(len(data)) {
		return nil, ErrGuideImageBusy
	}
	defer guideImageAdmissions.release(len(data))
	encoded, mime, width, height, err := encodeGuideImageWithSlot(ctx, data)
	if err != nil {
		return nil, err
	}
	backend, err := s.repo.Settings.Get(ctx, "storage_backend")
	if errors.Is(err, sql.ErrNoRows) {
		backend = "local"
	} else if err != nil {
		return nil, err
	}
	if backend == "" {
		backend = "local"
	}
	ext := ".jpg"
	if mime == "image/png" {
		ext = ".png"
	}
	key := "guide-images/" + id + "/" + uuid.NewString() + ext
	if s.storage == nil {
		return nil, errors.New("guide image storage unavailable")
	}
	if _, err = s.storage.UploadFile(ctx, backend, key, bytes.NewReader(encoded), int64(len(encoded)), mime); err != nil {
		return nil, err
	}
	result := &repository.GuideImage{ID: id, CreatedBy: adminID, RequestHash: hash, Backend: backend, Key: key, Mime: mime, Size: int64(len(encoded)), OriginalSize: int64(len(data)), Width: width, Height: height}
	if owner {
		err = s.repo.CreateOwnerGuideImage(ctx, result)
	} else {
		err = s.repo.CreateGuideImage(ctx, result)
	}
	if err == nil {
		return result, nil
	}
	// A lost commit acknowledgement must never delete a successfully committed asset.
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	saved, lookupErr := s.repo.GetGuideImage(checkCtx, id)
	discard := func() {
		cleanupCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer stop()
		_ = s.storage.DeleteFile(cleanupCtx, backend, key)
	}
	if lookupErr == nil {
		if saved.Key != key || saved.Backend != backend {
			discard()
		}
		if saved.DeleteRequestedAt.Valid {
			return nil, repository.ErrGuideImageUnavailable
		}
		if saved.RequestHash == hash && saved.CreatedBy == adminID {
			return accept(saved)
		}
		return nil, ErrGuideImageConflict
	}
	if !errors.Is(err, repository.ErrGuideImageCommitUnknown) {
		discard()
	} else {
		slog.Warn("Guide image save was not confirmed; uploaded object retained for recovery", "image_id", id)
	}
	return nil, err
}

func encodeGuideImageWithSlot(ctx context.Context, data []byte) ([]byte, string, int, int, error) {
	select {
	case <-ctx.Done():
		return nil, "", 0, 0, ctx.Err()
	case guideImageSlot <- struct{}{}:
	}
	defer func() { <-guideImageSlot }()
	return encodeGuideImage(ctx, data)
}

// Persist intent before touching storage; a failed storage operation remains retryable.
// The metadata tombstone is retained even after purge to reject stale upload retries.
func (s *GuideImagesService) Delete(ctx context.Context, id string) error {
	return s.delete(ctx, id, "", false)
}
func (s *GuideImagesService) DeleteOwner(ctx context.Context, id, revision string) error {
	if err := actor.FromContext(ctx).Authorize(actor.Owner, ""); err != nil {
		return err
	}
	return s.delete(ctx, id, revision, true)
}
func (s *GuideImagesService) delete(ctx context.Context, id, revision string, owner bool) error {
	if s == nil || s.storage == nil {
		return errors.New("guide image storage unavailable")
	}
	return s.repo.WithMediaGC(ctx, func(ctx context.Context, repo *repository.Repository) error {
		var asset *repository.GuideImage
		var err error
		if owner {
			asset, err = repo.RequestOwnerGuideImageDeletion(ctx, id, revision)
		} else {
			asset, err = repo.RequestGuideImageDeletion(ctx, id)
		}
		if err != nil {
			return err
		}
		if asset.PurgedAt.Valid {
			return nil
		}
		if err := s.storage.DeleteFile(ctx, asset.Backend, asset.Key); err != nil {
			return err
		}
		if owner {
			return repo.FinishOwnerGuideImageDeletion(ctx, id, asset.Revision)
		}
		return repo.FinishGuideImageDeletion(ctx, id)
	})
}
func (s *GuideImagesService) Open(ctx context.Context, image *repository.GuideImage) (io.ReadSeekCloser, error) {
	if s == nil || s.storage == nil {
		return nil, fmt.Errorf("guide image storage unavailable")
	}
	return s.storage.OpenFile(ctx, image.Backend, image.Key)
}

func encodeGuideImage(ctx context.Context, data []byte) ([]byte, string, int, int, error) {
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (kind != "jpeg" && kind != "png") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 20000 || cfg.Height > 20000 || int64(cfg.Width)*int64(cfg.Height) > 24_000_000 {
		return nil, "", 0, 0, ErrGuideImageInvalid
	}
	if err = ctx.Err(); err != nil {
		return nil, "", 0, 0, err
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", 0, 0, ErrGuideImageInvalid
	}
	width, height := cfg.Width, cfg.Height
	longScreenshot := float64(max(width, height))/float64(min(width, height)) > 2.4
	if !longScreenshot && max(width, height) > 2560 {
		scale := 2560 / float64(max(width, height))
		width = max(1, int(math.Round(float64(width)*scale)))
		height = max(1, int(math.Round(float64(height)*scale)))
		src, err = resizeGuideImage(ctx, src, width, height)
		if err != nil {
			return nil, "", 0, 0, err
		}
	}
	if kind == "jpeg" {
		src, err = orientGuideImage(ctx, src, supportJPEGOrientation(data))
		if err != nil {
			return nil, "", 0, 0, err
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, "", 0, 0, err
	}
	var out bytes.Buffer
	mime := "image/jpeg"
	if kind == "png" {
		mime = "image/png"
		err = (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&out, src)
	} else {
		err = jpeg.Encode(&out, src, &jpeg.Options{Quality: 84})
	}
	if err != nil {
		return nil, "", 0, 0, err
	}
	if out.Len() > GuideImageInputLimit {
		return nil, "", 0, 0, ErrGuideImageInvalid
	}
	if err = ctx.Err(); err != nil {
		return nil, "", 0, 0, err
	}
	bounds := src.Bounds()
	return out.Bytes(), mime, bounds.Dx(), bounds.Dy(), nil
}
func resizeGuideImage(ctx context.Context, src image.Image, width, height int) (image.Image, error) {
	b := src.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	sx, sy := float64(b.Dx())/float64(width), float64(b.Dy())/float64(height)
	for y := 0; y < height; y++ {
		if y%16 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		fy := max(0, (float64(y)+.5)*sy-.5)
		y0 := int(fy)
		y1 := min(y0+1, b.Dy()-1)
		wy := fy - float64(y0)
		for x := 0; x < width; x++ {
			fx := max(0, (float64(x)+.5)*sx-.5)
			x0 := int(fx)
			x1 := min(x0+1, b.Dx()-1)
			wx := fx - float64(x0)
			at := y*dst.Stride + x*4
			for channel := 0; channel < 4; channel++ {
				top := float64(rgba.Pix[y0*rgba.Stride+x0*4+channel])*(1-wx) + float64(rgba.Pix[y0*rgba.Stride+x1*4+channel])*wx
				bottom := float64(rgba.Pix[y1*rgba.Stride+x0*4+channel])*(1-wx) + float64(rgba.Pix[y1*rgba.Stride+x1*4+channel])*wx
				dst.Pix[at+channel] = byte(math.Round(top*(1-wy) + bottom*wy))
			}
		}
	}
	return dst, nil
}
func orientGuideImage(ctx context.Context, src image.Image, orientation uint16) (image.Image, error) {
	if orientation < 2 || orientation > 8 {
		return src, nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		if y%16 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		for x := 0; x < dw; x++ {
			sx, sy := x, y
			switch orientation {
			case 2:
				sx = w - 1 - x
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sy = h - 1 - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			dst.Set(x, y, src.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst, nil
}
