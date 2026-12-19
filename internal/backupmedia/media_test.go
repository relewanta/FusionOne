package backupmedia

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type memoryStore struct {
	data   map[string][]byte
	writes int
}

func (s *memoryStore) Open(_ context.Context, key string) (io.ReadCloser, error) {
	value, exists := s.data[key]
	if !exists {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(value)), nil
}
func (s *memoryStore) Put(_ context.Context, obj Object, r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.data[obj.Key] = data
	s.writes++
	return nil
}
func TestBackupMediaRoundTripAndConflicts(t *testing.T) {
	ctx := context.Background()
	source := &memoryStore{data: map[string][]byte{"guide-images/test/image.jpg": []byte("guide image"), "support/video.mp4": []byte("video data")}}
	objects := []Object{{Key: "guide-images/test/image.jpg", Size: 11, MIME: "image/jpeg"}, {Key: "support/video.mp4", Size: 10, MIME: "video/mp4"}}
	var archive bytes.Buffer
	require.NoError(t, Export(ctx, objects, source, &archive))
	index, err := Inspect(bytes.NewReader(archive.Bytes()))
	require.NoError(t, err)
	require.Len(t, index, 2)
	target := &memoryStore{data: map[string][]byte{}}
	require.NoError(t, Restore(ctx, bytes.NewReader(archive.Bytes()), target))
	require.Equal(t, source.data, target.data)
	require.Equal(t, 2, target.writes)
	require.NoError(t, Restore(ctx, bytes.NewReader(archive.Bytes()), target))
	require.Equal(t, 2, target.writes, "existing identical objects are not rewritten")
	target.data["support/video.mp4"] = []byte("newer content")
	require.ErrorContains(t, Restore(ctx, bytes.NewReader(archive.Bytes()), target), "conflicting")
	require.Equal(t, []byte("newer content"), target.data["support/video.mp4"])
	broken := bytes.Replace(archive.Bytes(), []byte("guide image"), []byte("badxx image"), 1)
	target = &memoryStore{data: map[string][]byte{}}
	require.Error(t, Restore(ctx, bytes.NewReader(broken), target))
	require.Zero(t, target.writes, "validate everything before first write")
	require.Error(t, Export(ctx, []Object{{Key: "missing.jpg", Size: 1}}, source, io.Discard))
	require.Error(t, Export(ctx, []Object{{Key: "../escape", Size: 1}}, source, io.Discard))
}
func TestBackupMediaRejectsLinksDuplicatesAndIncompleteIndex(t *testing.T) {
	for _, kind := range []byte{tar.TypeSymlink, tar.TypeLink, tar.TypeChar} {
		var buf bytes.Buffer
		writer := tar.NewWriter(&buf)
		require.NoError(t, writer.WriteHeader(&tar.Header{Name: "objects/a", Typeflag: kind, Linkname: "/etc/passwd"}))
		writer.Close()
		_, err := Inspect(bytes.NewReader(buf.Bytes()))
		require.Error(t, err)
	}
	var buf bytes.Buffer
	require.NoError(t, Export(context.Background(), nil, nil, &buf))
	index, err := Inspect(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	require.Empty(t, index)
	var broken bytes.Buffer
	writer := tar.NewWriter(&broken)
	raw, _ := json.Marshal([]Object{{Key: "ghost", Size: 1, SHA256: strings.Repeat("0", 64)}})
	require.NoError(t, writer.WriteHeader(&tar.Header{Name: indexName, Typeflag: tar.TypeReg, Size: int64(len(raw))}))
	_, err = writer.Write(raw)
	require.NoError(t, err)
	writer.Close()
	_, err = Inspect(bytes.NewReader(broken.Bytes()))
	require.Error(t, err)
}
