package storage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocalStorageCannotEscapeItsDirectory(t *testing.T) {
	base := t.TempDir()
	store, err := NewLocalStorage(filepath.Join(base, "uploads"))
	require.NoError(t, err)
	_, err = store.UploadFile(context.Background(), "../outside.txt", strings.NewReader("private"), 7, "text/plain")
	require.Error(t, err)
	_, err = os.Stat(filepath.Join(base, "outside.txt"))
	require.True(t, os.IsNotExist(err))
	err = os.WriteFile(filepath.Join(base, "keep.txt"), []byte("keep"), 0600)
	require.NoError(t, err)
	require.Error(t, store.DeleteFile(context.Background(), "../keep.txt"))
	data, err := os.ReadFile(filepath.Join(base, "keep.txt"))
	require.NoError(t, err)
	require.Equal(t, "keep", string(data))
}

func TestLocalStorageBlocksSymlinksAndPreservesExistingFiles(t *testing.T) {
	base := t.TempDir()
	store, err := NewLocalStorage(filepath.Join(base, "uploads"))
	require.NoError(t, err)
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.Mkdir(outside, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("private"), 0600))
	require.NoError(t, os.Symlink(outside, filepath.Join(base, "uploads", "escape")))
	_, err = store.Open(context.Background(), "escape/secret.txt")
	require.Error(t, err)
	_, err = store.UploadFile(context.Background(), "escape/new.txt", strings.NewReader("new"), 3, "text/plain")
	require.Error(t, err)
	require.Error(t, store.DeleteFile(context.Background(), "escape/secret.txt"))
	_, err = store.UploadFile(context.Background(), "support/safe.txt", strings.NewReader("original"), 8, "text/plain")
	require.NoError(t, err)
	_, err = store.UploadFile(context.Background(), "support/safe.txt", strings.NewReader("replacement"), 11, "text/plain")
	require.Error(t, err)
	content, err := os.ReadFile(filepath.Join(base, "uploads", "support", "safe.txt"))
	require.NoError(t, err)
	require.Equal(t, "original", string(content))
}

func TestStorageLocalLifecycleRejectsUnknownBackendWithoutTouchingFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	manager, err := NewManager(nil)
	require.NoError(t, err)
	ctx := t.Context()
	_, err = manager.UploadFile(ctx, "local", "support/one", strings.NewReader("private"), 7, "text/plain")
	require.NoError(t, err)
	_, err = manager.UploadFile(ctx, "retired", "support/one", strings.NewReader("changed"), 7, "text/plain")
	require.Error(t, err)
	require.Error(t, manager.DeleteFile(ctx, "retired", "support/one"))
	_, err = manager.OpenFile(ctx, "retired", "support/one")
	require.Error(t, err)
	_, err = manager.GetFileURL(ctx, "retired", "support/one", "")
	require.Error(t, err)
	content, err := manager.OpenFile(ctx, "local", "support/one")
	require.NoError(t, err)
	raw, err := io.ReadAll(content)
	require.NoError(t, err)
	require.NoError(t, content.Close())
	require.Equal(t, "private", string(raw))
	require.NoError(t, manager.DeleteFile(ctx, "local", "support/one"))
	_, err = manager.OpenFile(ctx, "local", "support/one")
	require.Error(t, err)
}
