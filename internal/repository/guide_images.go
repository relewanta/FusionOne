package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

const GuideImageStorageLimit int64 = 512 << 20

var ErrGuideImageQuota = errors.New("guide image storage quota exceeded")
var ErrGuideImageCommitUnknown = errors.New("guide image commit was not confirmed")
var ErrGuideImageInUse = errors.New("guide image is referenced by a saved article")
var ErrGuideImageUnavailable = errors.New("guide image was deleted or is unavailable")

type GuideImage struct {
	OwnerRevision     int64         `json:"-"`
	Revision          string        `json:"revision"`
	DeleteOperationID uuid.NullUUID `json:"-"`
	ID                string        `json:"id"`
	CreatedBy         int           `json:"-"`
	RequestHash       string        `json:"-"`
	Backend           string        `json:"-"`
	Key               string        `json:"-"`
	Mime              string        `json:"mime_type"`
	Size              int64         `json:"size"`
	OriginalSize      int64         `json:"original_size"`
	Width             int           `json:"width"`
	Height            int           `json:"height"`
	CreatedAt         time.Time     `json:"-"`
	DeleteRequestedAt sql.NullTime  `json:"-"`
	PurgedAt          sql.NullTime  `json:"-"`
}

func (image GuideImage) URL() string { return "/api/web/guide-images/" + image.ID }
func (r *Repository) GetGuideImage(ctx context.Context, id string) (*GuideImage, error) {
	var image GuideImage
	err := r.db.QueryRowContext(ctx, `SELECT id,COALESCE(created_by,0),request_hash,storage_backend,storage_key,mime_type,size,original_size,width,height,created_at,delete_requested_at,purged_at,owner_revision,delete_operation_id FROM guide_images WHERE id=$1`, id).Scan(&image.ID, &image.CreatedBy, &image.RequestHash, &image.Backend, &image.Key, &image.Mime, &image.Size, &image.OriginalSize, &image.Width, &image.Height, &image.CreatedAt, &image.DeleteRequestedAt, &image.PurgedAt, &image.OwnerRevision, &image.DeleteOperationID)
	if err == nil {
		image.Revision, err = guideImageRevision(&image)
	}
	return &image, err
}
func (r *Repository) CreateGuideImage(ctx context.Context, asset *GuideImage) error {
	return r.createGuideImage(ctx, asset, false)
}
func (r *Repository) createGuideImage(ctx context.Context, asset *GuideImage, owner bool) error {
	tx, err := r.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(746249622)`); err != nil {
		return err
	}
	var total int64
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(size),0),COUNT(*) FROM guide_images WHERE purged_at IS NULL`).Scan(&total, &count); err != nil {
		return err
	}
	if total+asset.Size > GuideImageStorageLimit || count >= 2000 {
		return ErrGuideImageQuota
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO guide_images(id,created_by,request_hash,storage_backend,storage_key,mime_type,size,original_size,width,height) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING created_at`, asset.ID, asset.CreatedBy, asset.RequestHash, asset.Backend, asset.Key, asset.Mime, asset.Size, asset.OriginalSize, asset.Width, asset.Height).Scan(&asset.CreatedAt)
	if err != nil {
		return err
	}
	if owner {
		bound := newRepository(r.conn, tx)
		stored, e := bound.GetGuideImage(ctx, asset.ID)
		if e != nil {
			return e
		}
		*asset = *stored
		if e = bound.WriteOwnerAudit(ctx, OwnerAudit{Resource: "guide_image", SubjectID: asset.ID, Action: "create", AfterRevision: asset.Revision, ChangedFields: []string{"metadata"}}); e != nil {
			return e
		}
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("%w: %w", ErrGuideImageCommitUnknown, err)
	}
	return nil
}

type GuideImageUse struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Published bool   `json:"published"`
}
type GuideImageItem struct {
	GuideImage
	URL      string          `json:"url"`
	Created  time.Time       `json:"created_at"`
	Deleting bool            `json:"deleting"`
	UsedIn   []GuideImageUse `json:"used_in"`
}

func (r *Repository) savedGuideArticles(ctx context.Context) ([]GuideArticle, error) {
	raw, err := r.Settings.Get(ctx, "guide_articles")
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, nil
	}
	var articles []GuideArticle
	err = json.Unmarshal([]byte(raw), &articles)
	return articles, err
}

// Conservative reference checks also protect drafts and links in explanatory text.
func GuideImageUses(articles []GuideArticle, id string) []GuideImageUse {
	uses := []GuideImageUse{}
	for _, article := range articles {
		if strings.Contains(strings.ToLower(article.Body), "/api/web/guide-images/"+id) || strings.Contains(strings.ToLower(article.Body), "/api/admin/guide-images/"+id) {
			uses = append(uses, GuideImageUse{article.Slug, article.Title, article.Published})
		}
	}
	return uses
}

func (r *Repository) ListGuideImages(ctx context.Context) ([]GuideImageItem, error) {
	items := []GuideImageItem{}
	err := r.WithTx(ctx, func(repo *Repository) error {
		if err := repo.LockAdminSettings(ctx); err != nil {
			return err
		}
		articles, err := repo.savedGuideArticles(ctx)
		if err != nil {
			return err
		}
		usage := map[string][]GuideImageUse{}
		for _, article := range articles {
			seen := map[string]bool{}
			for _, match := range guideImageReferences.FindAllStringSubmatch(article.Body, -1) {
				id := strings.ToLower(match[1])
				if !seen[id] {
					usage[id] = append(usage[id], GuideImageUse{article.Slug, article.Title, article.Published})
					seen[id] = true
				}
			}
		}
		rows, err := repo.db.QueryContext(ctx, `SELECT id,mime_type,size,original_size,width,height,created_at,delete_requested_at IS NOT NULL,owner_revision FROM guide_images WHERE purged_at IS NULL ORDER BY created_at DESC,id DESC LIMIT 2000`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item GuideImageItem
			if err := rows.Scan(&item.ID, &item.Mime, &item.Size, &item.OriginalSize, &item.Width, &item.Height, &item.Created, &item.Deleting, &item.OwnerRevision); err != nil {
				return err
			}
			item.DeleteRequestedAt.Valid = item.Deleting
			item.Revision, err = guideImageRevision(&item.GuideImage)
			if err != nil {
				return err
			}
			item.URL = item.GuideImage.URL()
			item.UsedIn = usage[item.ID]
			if item.UsedIn == nil {
				item.UsedIn = []GuideImageUse{}
			}
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, err
}

// The same lock as settings saves closes the check/delete versus save race.
func (r *Repository) RequestGuideImageDeletion(ctx context.Context, id string) (*GuideImage, error) {
	var asset *GuideImage
	err := r.WithTx(ctx, func(repo *Repository) error {
		if err := repo.LockAdminSettings(ctx); err != nil {
			return err
		}
		var err error
		asset, err = repo.GetGuideImage(ctx, id)
		if err != nil {
			return err
		}
		if asset.PurgedAt.Valid {
			return nil
		}
		articles, err := repo.savedGuideArticles(ctx)
		if err != nil {
			return err
		}
		if len(GuideImageUses(articles, id)) > 0 {
			return ErrGuideImageInUse
		}
		_, err = repo.db.ExecContext(ctx, `UPDATE guide_images SET delete_requested_at=COALESCE(delete_requested_at,NOW()) WHERE id=$1`, id)
		return err
	})
	return asset, err
}

func (r *Repository) FinishGuideImageDeletion(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE guide_images SET purged_at=COALESCE(purged_at,NOW()) WHERE id=$1 AND delete_requested_at IS NOT NULL`, id)
	return err
}

var guideImageReferences = regexp.MustCompile(`(?i)/api/(?:web|admin)/guide-images/([a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12})`)

// Call while holding LockAdminSettings, before writing the new article bodies.
func (r *Repository) ValidateGuideImageReferences(ctx context.Context, articles []GuideArticle) error {
	ids := map[string]bool{}
	for _, article := range articles {
		for _, match := range guideImageReferences.FindAllStringSubmatch(article.Body, -1) {
			ids[strings.ToLower(match[1])] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	values := make([]string, 0, len(ids))
	for id := range ids {
		values = append(values, id)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM guide_images WHERE id=ANY($1::uuid[]) AND delete_requested_at IS NULL`, pq.Array(values))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		delete(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) > 0 {
		return ErrGuideImageUnavailable
	}
	return nil
}
func (r *Repository) GuideImagePublished(ctx context.Context, id string) (bool, error) {
	raw, err := r.Settings.Get(ctx, "guide_articles")
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var articles []GuideArticle
	if err = json.Unmarshal([]byte(raw), &articles); err != nil {
		return false, err
	}
	target := "/api/web/guide-images/" + id
	for _, article := range articles {
		if article.Published && strings.Contains(article.Body, target) {
			return true, nil
		}
	}
	return false, nil
}
