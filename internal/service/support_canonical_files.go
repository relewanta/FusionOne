package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/storage"
	"remnawave-fusion/internal/supportbudget"
)

func (s *SupportService) SendR1SupportFile(ctx context.Context, c supportdto.Command, data []byte, name string) (supportdto.Message, error) {
	var out supportdto.Message
	c.Text = strings.TrimSpace(c.Text)
	if !utf8.ValidString(c.Text) || strings.ContainsRune(c.Text, 0) || ValidateSupportMessage(c.Text, data, DetectSupportContentType(data)) != nil || len(data) == 0 {
		return out, ErrSupportText
	}
	if s == nil || s.r1 == nil {
		return out, fmt.Errorf("canonical support unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ctx, slot, err := supportbudget.Default.Slot(ctx)
	if err != nil {
		return out, err
	}
	defer slot()
	ctx, memory, err := supportbudget.Default.Memory(ctx, int64(len(data)))
	if err != nil {
		return out, err
	}
	defer memory()
	limit := 200
	if s.cfg != nil && s.cfg.SupportUploadDailyMB > 0 {
		limit = s.cfg.SupportUploadDailyMB
	}
	if int64(limit) > math.MaxInt64>>20 {
		return out, fmt.Errorf("invalid support budget")
	}
	metadata := func(data []byte, name string) supportdto.FileInput {
		return supportdto.FileInput{Name: name, MIME: DetectSupportContentType(data), Hash: fmt.Sprintf("%x", sha256.Sum256(data)), Size: int64(len(data))}
	}
	raw := metadata(data, name)
	return s.r1.SendFile(ctx, c, raw, int64(limit)<<20, func(ctx context.Context) (supportdto.FileInput, error) {
		data, _, name = prepareSupportMedia(ctx, data, name)
		if err := ctx.Err(); err != nil {
			return supportdto.FileInput{}, err
		}
		return metadata(data, name), nil
	}, func(ctx context.Context, f supportdto.File) error {
		store, err := storage.NewManager(s.cfg)
		if err != nil {
			return err
		}
		_, err = store.UploadFile(ctx, "local", f.Key, bytes.NewReader(data), f.Size, f.MIME)
		return err
	})
}
func (s *SupportService) R1SupportFile(ctx context.Context, id string) (supportdto.File, error) {
	return s.r1.File(ctx, id)
}
func (s *SupportService) CollectR1SupportFiles(ctx context.Context) (int, error) {
	return s.r1.CollectFiles(ctx, func(ctx context.Context, f supportdto.File) error {
		store, err := storage.NewManager(s.cfg)
		if err != nil {
			return err
		}
		return store.DeleteFile(ctx, "local", f.Key)
	})
}
