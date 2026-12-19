package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/supportbudget"
	"time"
)

func supportMediaFingerprint(text string, data []byte, m *IncomingMedia) string {
	if m == nil {
		return supportFingerprint(text, data)
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%s", text, m.Identity, m.Size, m.FileName, m.Type)))
	return hex.EncodeToString(sum[:])
}
func (s *SupportService) supportCommand(ctx context.Context, kind, id, key, fingerprint string, size int64, fn func(context.Context, *SupportService) error) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if size > 0 {
		next, release, err := supportbudget.Default.Slot(ctx)
		if err != nil {
			return err
		}
		defer release()
		ctx = next
	}
	var validators []func(*repository.Repository) error
	if kind == "admin" {
		validators = append(validators, func(repo *repository.Repository) error {
			command := *s
			command.repo = repo
			_, err := command.currentSupportActor(ctx)
			return err
		})
	}
	return s.repo.WithSupportRequest(ctx, kind, id, key, fingerprint, func(repo *repository.Repository) error { command := *s; command.repo = repo; return fn(ctx, &command) }, validators...)
}
