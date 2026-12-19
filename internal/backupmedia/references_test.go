package backupmedia

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/stretchr/testify/require"
	"io"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestIndexedMediaPreservesV1AndRejectsPartialCopies(t *testing.T) {
	data := []byte("immutable")
	source := &memoryStore{data: map[string][]byte{"support/one": data}}
	obj := Object{Key: "support/one", Size: int64(len(data)), MIME: "image/png"}
	var old, current bytes.Buffer
	require.NoError(t, Export(context.Background(), []Object{obj}, source, &old))
	index, e := ExportIndexed(context.Background(), []Object{obj, obj}, source, &current)
	require.NoError(t, e)
	require.Equal(t, old.Bytes(), current.Bytes())
	require.Len(t, index, 1)
	sum := sha256.Sum256(data)
	require.Equal(t, hex.EncodeToString(sum[:]), index[0].SHA256)
	checked, e := Inspect(bytes.NewReader(current.Bytes()))
	require.NoError(t, e)
	require.Equal(t, index, checked)
	for _, bad := range []Object{{Key: obj.Key, Size: obj.Size + 1}, {Key: obj.Key, Size: obj.Size - 1}, {Key: "missing", Size: 1}, {Key: obj.Key, Size: math.MaxInt64}, {Key: "../escape", Size: 1}, {Key: obj.Key, Size: obj.Size, SHA256: strings.Repeat("0", 64)}} {
		got, e := ExportIndexed(context.Background(), []Object{bad}, source, io.Discard)
		require.Error(t, e)
		require.Nil(t, got)
	}
	for _, bad := range []Object{{Key: obj.Key, Size: obj.Size + 1, MIME: obj.MIME}, {Key: obj.Key, Size: obj.Size, MIME: "other"}} {
		got, e := ExportIndexed(context.Background(), []Object{obj, bad}, source, io.Discard)
		require.Error(t, e)
		require.Nil(t, got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, e := ExportIndexed(ctx, nil, nil, io.Discard)
	require.ErrorIs(t, e, context.Canceled)
	require.Nil(t, got)
}

func TestCanonicalSnapshotIncludesGuideMedia(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='files' AND column_name='object_ref')`)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	query := `SELECT backend,storage_key,mime_type,size,content_hash FROM (
 SELECT 'local'::text AS backend,object_ref AS storage_key,mime_type,size_bytes AS size,content_hash FROM files WHERE state='attached'
 UNION ALL SELECT storage_backend,storage_key,mime_type,size,'' FROM guide_images WHERE purged_at IS NULL
 ) media ORDER BY backend,storage_key`
	mock.ExpectQuery(regexp.QuoteMeta(query)).WillReturnRows(sqlmock.NewRows([]string{"backend", "storage_key", "mime_type", "size", "content_hash"}).
		AddRow("local", "support/file", "image/png", 3, "abc").
		AddRow("local", "guide/image", "image/jpeg", 4, ""))
	refs, err := SnapshotMediaObjects(context.Background(), db)
	require.NoError(t, err)
	require.Equal(t, []Object{{Key: "support/file", MIME: "image/png", Size: 3, SHA256: "abc"}, {Key: "guide/image", MIME: "image/jpeg", Size: 4}}, refs["local"])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSnapshotMediaReferencesRejectUnknownAndConflictingMetadata(t *testing.T) {
	db, _ := snapshotDB(t)
	ctx := context.Background()
	_, e := db.Exec(`INSERT INTO files VALUES('local','support/old','image/png',3,'ready'),('local','support/staged','image/png',3,'staged'); INSERT INTO guide_images VALUES('local','support/old','image/png',3,NULL)`)
	require.NoError(t, e)
	refs, e := SnapshotMediaObjects(ctx, db)
	require.NoError(t, e)
	require.Len(t, refs["local"], 2)
	_, e = db.Exec(`INSERT INTO files VALUES('local','support/old','image/png',4,'ready')`)
	require.NoError(t, e)
	_, e = SnapshotMediaObjects(ctx, db)
	require.ErrorContains(t, e, "conflicting")
	_, e = db.Exec(`DELETE FROM files WHERE size=4; INSERT INTO files VALUES('unverified','bad','image/png',1,'ready')`)
	require.NoError(t, e)
	_, e = SnapshotMediaObjects(ctx, db)
	require.ErrorContains(t, e, "invalid")
}
