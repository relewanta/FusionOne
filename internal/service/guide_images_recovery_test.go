package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"image"
	"image/png"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/storage"
	"testing"
	"time"
)

type guideObjectKeyCapture struct{ match func(string) }

func (c guideObjectKeyCapture) Match(value driver.Value) bool {
	key, ok := value.(string)
	if ok {
		c.match(key)
	}
	return ok
}
func TestGuideImageLostCommitAcknowledgementKeepsStoredObject(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := repository.New(db)
	t.Chdir(t.TempDir())
	manager, err := storage.NewManager(&config.Config{})
	require.NoError(t, err)
	var input bytes.Buffer
	require.NoError(t, png.Encode(&input, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	data := input.Bytes()
	id := uuid.NewString()
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	created := time.Now().UTC()
	const adminID = 7
	mock.ExpectQuery("SELECT id,COALESCE").WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT value FROM settings").WithArgs("storage_backend").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow("local"))
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT COALESCE").WillReturnRows(sqlmock.NewRows([]string{"size", "count"}).AddRow(0, 0))
	recovered := sqlmock.NewRows([]string{"id", "created_by", "request_hash", "storage_backend", "storage_key", "mime_type", "size", "original_size", "width", "height", "created_at", "delete_requested_at", "purged_at", "owner_revision", "delete_operation_id"})
	capture := guideObjectKeyCapture{match: func(key string) {
		recovered.AddRow(id, adminID, digest, "local", key, "image/png", len(data), len(data), 2, 2, created, nil, nil, 1, nil)
	}}
	mock.ExpectQuery("INSERT INTO guide_images").WithArgs(id, adminID, digest, "local", capture, "image/png", sqlmock.AnyArg(), int64(len(data)), 2, 2).WillReturnRows(sqlmock.NewRows([]string{"created_at"}).AddRow(created))
	mock.ExpectCommit().WillReturnError(errors.New("commit response lost"))
	mock.ExpectQuery("SELECT id,COALESCE").WithArgs(id).WillReturnRows(recovered)
	svc := NewGuideImagesService(repo, manager)
	result, err := svc.Upload(context.Background(), id, adminID, data)
	require.NoError(t, err)
	require.Equal(t, id, result.ID)
	file, err := manager.OpenLocalFile(context.Background(), result.Key)
	require.NoError(t, err, "a committed asset must survive lost acknowledgement")
	file.Close()
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGuideImageTimeoutWhileQueuedReleasesAdmissionAndDecoderWait(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	var input bytes.Buffer
	require.NoError(t, png.Encode(&input, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	id := uuid.NewString()
	mock.ExpectQuery("SELECT id,COALESCE").WithArgs(id).WillReturnError(sql.ErrNoRows)
	guideImageSlot <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = NewGuideImagesService(repository.New(db), nil).Upload(ctx, id, 7, input.Bytes())
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Len(t, guideImageSlot, 1, "the timed out waiter must not occupy the decoder")
	<-guideImageSlot
	var requests, size int
	guideImageAdmissions.mu.Lock()
	requests, size = guideImageAdmissions.requests, guideImageAdmissions.bytes
	guideImageAdmissions.mu.Unlock()
	require.Zero(t, requests, "timeout releases the bounded queue reservation")
	require.Zero(t, size, "timeout releases input-memory accounting")
	require.NoError(t, mock.ExpectationsWereMet())
}
