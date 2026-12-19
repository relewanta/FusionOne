package admin

import (
	"context"
	"database/sql"
	"encoding/base64"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/storage"
	"testing"
	"time"
)

func ownerGuideLab(t *testing.T) (*sql.DB, *Handler, context.Context, *service.GuideImagesService, []byte) {
	t.Helper()
	db, h, ctx := ownerOperationsLab(t)
	t.Chdir(t.TempDir())
	manager, err := storage.NewManager(&config.Config{})
	require.NoError(t, err)
	return db, h, ctx, service.NewGuideImagesService(h.repo, manager), syntheticGuidePNG(t)
}
func syntheticGuidePNG(t *testing.T) []byte {
	t.Helper()
	raw := syntheticLogo(t, 31)
	// Reuse the existing encoder fixture without duplicating image generation.
	data, err := base64.StdEncoding.DecodeString(raw)
	require.NoError(t, err)
	return data
}
func TestOwnerMutationSQLGuideAuditAndStorageRecovery(t *testing.T) {
	db, h, ctx, svc, data := ownerGuideLab(t)
	id := uuid.NewString()
	admin := mustOwnerID(t, ctx)
	_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_guide_audit CHECK(resource<>'guide_image') NOT VALID`)
	require.NoError(t, err)
	asset, err := svc.UploadOwner(ctx, id, admin, data)
	require.Error(t, err)
	require.Nil(t, asset)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM guide_images`).Scan(&n))
	require.Zero(t, n)
	files, err := filepath.Glob("data/uploads/guide-images/" + id + "/*")
	require.NoError(t, err)
	require.Empty(t, files, "rolled back upload candidate cleaned")
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_guide_audit`)
	require.NoError(t, err)
	asset, err = svc.UploadOwner(ctx, id, admin, data)
	require.NoError(t, err)
	require.NotEmpty(t, asset.Revision)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_guide_audit CHECK(resource<>'guide_image') NOT VALID`)
	require.NoError(t, err)
	err = svc.DeleteOwner(ctx, id, asset.Revision)
	require.Error(t, err)
	require.FileExists(t, filepath.Join("data/uploads", asset.Key))
	current, err := h.repo.GetGuideImage(ctx, id)
	require.NoError(t, err)
	require.False(t, current.DeleteRequestedAt.Valid)
	require.Equal(t, asset.Revision, current.Revision)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_guide_audit`)
	require.NoError(t, err)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_guide_purge CHECK(NOT(resource='guide_image' AND changed_fields ? 'purged')) NOT VALID`)
	require.NoError(t, err)
	err = svc.DeleteOwner(ctx, id, asset.Revision)
	require.Error(t, err)
	_, err = os.Stat(filepath.Join("data/uploads", asset.Key))
	require.True(t, os.IsNotExist(err))
	current, err = h.repo.GetGuideImage(ctx, id)
	require.NoError(t, err)
	require.True(t, current.DeleteRequestedAt.Valid)
	require.False(t, current.PurgedAt.Valid)
	list, err := h.repo.ListGuideImages(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.True(t, list[0].Deleting)
	require.Equal(t, current.Revision, list[0].Revision)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_guide_purge`)
	require.NoError(t, err)
	require.NoError(t, svc.DeleteOwner(ctx, id, current.Revision))
	_, err = svc.UploadOwner(ctx, id, admin, data)
	require.ErrorIs(t, err, repository.ErrGuideImageUnavailable)
	list, err = h.repo.ListGuideImages(ctx)
	require.NoError(t, err)
	require.Empty(t, list)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE operation_id=$1`, current.DeleteOperationID.UUID).Scan(&n))
	require.Equal(t, 2, n)
	var audit string
	require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a WHERE resource='guide_image'`).Scan(&audit))
	require.NotContains(t, audit, asset.Key)
	require.NotContains(t, audit, asset.RequestHash)
}
func TestOwnerMutationSQLGuideReplayAndABA(t *testing.T) {
	db, _, ctx, svc, data := ownerGuideLab(t)
	id := uuid.NewString()
	admin := mustOwnerID(t, ctx)
	first, err := svc.UploadOwner(ctx, id, admin, data)
	require.NoError(t, err)
	again, err := svc.UploadOwner(ctx, id, admin, data)
	require.NoError(t, err)
	require.Equal(t, first.Revision, again.Revision)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='guide_image'`).Scan(&n))
	require.Equal(t, 1, n)
	_, err = db.Exec(`UPDATE guide_images SET width=width+1 WHERE id=$1`, id)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE guide_images SET width=width-1 WHERE id=$1`, id)
	require.NoError(t, err)
	require.ErrorIs(t, svc.DeleteOwner(ctx, id, first.Revision), repository.ErrOwnerOperationConflict)
	require.FileExists(t, filepath.Join("data/uploads", first.Key))
	_, err = db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, admin)
	require.NoError(t, err)
	_, err = svc.UploadOwner(ctx, id, admin, data)
	require.ErrorIs(t, err, actor.ErrForbidden, "replay requires fresh membership")
}
func TestOwnerMutationSQLGuideRevocationAfterWait(t *testing.T) {
	for _, kind := range []string{"create", "delete"} {
		t.Run(kind, func(t *testing.T) {
			db, h, ctx, svc, data := ownerGuideLab(t)
			id := uuid.NewString()
			admin := mustOwnerID(t, ctx)
			revision := ""
			prior := 0
			if kind == "delete" {
				asset, err := svc.UploadOwner(ctx, id, admin, data)
				require.NoError(t, err)
				revision = asset.Revision
				prior = 1
			}
			blocker, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer blocker.Rollback()
			key := 746249622
			if kind == "delete" {
				key = 821379104
			}
			_, err = blocker.Exec(`SELECT pg_advisory_xact_lock($1)`, key)
			require.NoError(t, err)
			token := "synthetic-guide-owner-token"
			now := time.Now().UTC()
			p := actor.FromContext(ctx).WithStaffSession(repository.SessionTokenDigest(token), now.Add(-time.Minute), now.Add(time.Hour))
			bound := actor.WithContext(ctx, p)
			result := make(chan error, 1)
			go func() {
				if kind == "create" {
					_, err := svc.UploadOwner(bound, id, admin, data)
					result <- err
				} else {
					result <- svc.DeleteOwner(bound, id, revision)
				}
			}()
			require.Eventually(t, func() bool {
				var n int
				e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT pg_advisory_xact_lock%'`).Scan(&n)
				return e == nil && n == 1
			}, 3*time.Second, 10*time.Millisecond)
			require.NoError(t, h.repo.RevokeSession(ctx, token, now.Add(time.Hour)))
			require.NoError(t, blocker.Commit())
			require.ErrorIs(t, <-result, actor.ErrForbidden)
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='guide_image'`).Scan(&n))
			require.Equal(t, prior, n)
			if kind == "create" {
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM guide_images WHERE id=$1`, id).Scan(&n))
				require.Zero(t, n)
			} else {
				asset, err := h.repo.GetGuideImage(ctx, id)
				require.NoError(t, err)
				require.False(t, asset.DeleteRequestedAt.Valid)
				require.FileExists(t, filepath.Join("data/uploads", asset.Key))
			}
		})
	}
}
