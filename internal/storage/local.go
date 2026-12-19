package storage

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

type LocalStorage struct {
	baseDir string
}

func NewLocalStorage(baseDir string) (*LocalStorage, error) {
	baseDir, err := filepath.Abs(baseDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(baseDir, 0750); err != nil {
		return nil, err
	}
	return &LocalStorage{baseDir: baseDir}, nil
}

func (s *LocalStorage) UploadFile(ctx context.Context, objectName string, reader io.Reader, objectSize int64, contentType string) (string, error) {
	if err := validLocalKey(objectName); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(s.baseDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.MkdirAll(path.Dir(objectName), 0750); err != nil {
		return "", err
	}
	// Never follow an existing destination or overwrite a different attachment.
	out, err := root.OpenFile(objectName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, reader)
	closeErr := out.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = root.Remove(objectName)
		return "", err
	}
	return objectName, nil
}

func (s *LocalStorage) GetFileURL(ctx context.Context, objectName string, disposition string) (string, error) {
	if err := validLocalKey(objectName); err != nil {
		return "", err
	}
	// Для локального хранилища мы формируем URL, заголовки будет проставлять HTTP Handler
	return "/api/files/" + objectName, nil
}

func (s *LocalStorage) DeleteFile(ctx context.Context, objectName string) error {
	if err := validLocalKey(objectName); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.baseDir)
	if err != nil {
		return err
	}
	defer root.Close()
	err = root.Remove(objectName)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func validLocalKey(name string) error {
	if name == "." || !fs.ValidPath(name) {
		return fmt.Errorf("invalid attachment storage key")
	}
	return nil
}

// Open uses the same directory boundary as upload/delete, including symlinks.
func (s *LocalStorage) Open(ctx context.Context, name string) (*os.File, error) {
	if err := validLocalKey(name); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.baseDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(name)
}
