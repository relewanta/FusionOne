package service

import (
	"bytes"
	"context"
	"fmt"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"path/filepath"
	"remnawave-fusion/internal/repository"
	"time"
)

func (s *SupportService) saveFile(ctx context.Context, reader io.Reader, size int64, mimeType, originalName string) (string, error) {
	if size > 20*1024*1024 {
		return "", fmt.Errorf("превышен максимальный размер файла (20MB)")
	}

	data, readErr := io.ReadAll(io.LimitReader(reader, 20*1024*1024+1))
	if readErr != nil {
		return "", readErr
	}
	if len(data) > 20*1024*1024 {
		return "", fmt.Errorf("файл должен быть не больше 20 МБ")
	}
	return s.saveFileBytes(ctx, data, mimeType, originalName)
}

func (s *SupportService) saveFileBytes(ctx context.Context, data []byte, mimeType, originalName string) (string, error) {
	if err := ValidateSupportFileSize(int64(len(data)), DetectSupportContentType(data)); err != nil {
		return "", err
	}
	data, mimeType, originalName = prepareSupportMedia(ctx, data, originalName)
	return s.savePreparedFileBytes(ctx, data, mimeType, originalName)
}

func (s *SupportService) savePreparedFileBytes(ctx context.Context, data []byte, mimeType, originalName string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	mimeType = DetectSupportContentType(data)
	if err := ValidateSupportFileSize(int64(len(data)), mimeType); err != nil {
		return "", err
	}
	if !isAllowedMimeType(mimeType) {
		return "", fmt.Errorf("тип файла не поддерживается")
	}
	reader := bytes.NewReader(data)
	size := int64(len(data))
	st := repository.GetSettings(s.repo.Settings, s.cfg)
	backend := st.StorageBackend
	if backend == "" {
		backend = "local"
	}

	fileID := uuid.New().String()
	safeName := filepath.Base(originalName)
	objectName := fmt.Sprintf("support/%s_%s", fileID, safeName)

	f := &repository.File{ID: fileID, OriginalFilename: safeName, MimeType: mimeType, Size: size, StorageBackend: backend, StorageKey: objectName}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	if err := s.repo.StageSupportFile(ctx, f, now); err != nil {
		return "", err
	}
	if _, err := s.storage.UploadFile(ctx, backend, objectName, reader, size, mimeType); err != nil {
		// A remote write timeout can complete after an attempted immediate delete.
		// Keep durable intent through the orphan grace, including an absent object.
		slog.Warn("Attachment upload failed; journal retained for orphan GC", "file_id", fileID)
		return "", err
	}
	if err := s.repo.ReadySupportFile(ctx, fileID); err != nil {
		s.compensateSupportFile(ctx, fileID)
		return "", err
	}

	return fileID, nil
}

func (s *SupportService) CleanupMedia(ctx context.Context) error {
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	if err := s.SweepSupportOrphans(ctx, now); err != nil {
		return err
	}

	st := repository.GetSettings(s.repo.Settings, s.cfg)
	if st.SupportMediaMaxDays > 0 {
		oldFiles, err := s.repo.File.GetOldFiles(ctx, st.SupportMediaMaxDays)
		if err != nil {
			return err
		}
		for _, f := range oldFiles {
			if _, err := s.deleteFileAndRecord(ctx, f); err != nil {
				return err
			}
		}
	}
	if maxSize := int64(st.SupportMediaMaxSizeMB) * 1024 * 1024; maxSize > 0 {
		totalSize, err := s.repo.File.GetTotalSize(ctx)
		if err != nil {
			return err
		}
		if totalSize > maxSize {
			oldestFiles, err := s.repo.File.GetOldestFiles(ctx)
			if err != nil {
				return err
			}
			for _, f := range oldestFiles {
				if totalSize <= maxSize {
					break
				}
				removed, err := s.deleteFileAndRecord(ctx, f)
				if err != nil {
					return err
				}
				if removed {
					totalSize -= f.Size
				}
			}
		}
	}
	return nil
}

func (s *SupportService) deleteFileAndRecord(ctx context.Context, f repository.File) (bool, error) {
	if s.storage == nil {
		return false, fmt.Errorf("хранилище вложений не настроено")
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	removed, err := s.repo.RemoveUnreferencedSupportFile(ctx, f.ID, &now, func(current repository.File) error {
		return s.storage.DeleteFile(ctx, current.StorageBackend, current.StorageKey)
	})
	return removed, err
}

func (s *SupportService) compensateSupportFile(ctx context.Context, id string) {
	if id == "" || s.storage == nil {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := s.repo.RemoveUnreferencedSupportFile(cleanup, id, nil, func(f repository.File) error { return s.storage.DeleteFile(cleanup, f.StorageBackend, f.StorageKey) })
	if err != nil {
		slog.Warn("Staged attachment cleanup deferred", "file_id", id)
	}
}
func (s *SupportService) SweepSupportOrphans(ctx context.Context, now time.Time) error {
	if s.storage == nil {
		return fmt.Errorf("attachment storage unavailable")
	}
	ids, err := s.repo.ExpiredSupportFiles(ctx, now)
	if err != nil {
		return err
	}
	for _, id := range ids {
		cleanup, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err = s.repo.RemoveUnreferencedSupportFile(cleanup, id, &now, func(f repository.File) error { return s.storage.DeleteFile(cleanup, f.StorageBackend, f.StorageKey) })
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}
