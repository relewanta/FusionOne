package service

import (
	"context"
	"fmt"
	"io"
	"math"
	"remnawave-fusion/internal/supportbudget"
	"time"
)

// Ingress counts submitted raw bytes, before image/video normalization. Budget
// reservations are attempt costs: cancellation or storage failure never refunds
// attacker-controlled traffic. No channel, subscription or client flag bypasses it.
func (s *SupportService) admitSupport(ctx context.Context, actor string, size int64) (context.Context, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	releaseSlot, releaseMemory := func() {}, func() {}
	release := func() { releaseMemory(); releaseSlot(); cancel() }
	if size < 0 {
		release()
		return ctx, nil, fmt.Errorf("invalid attachment size")
	}
	if size > 0 {
		var err error
		ctx, releaseSlot, err = supportbudget.Default.Slot(ctx)
		if err != nil {
			cancel()
			return ctx, nil, err
		}
		ctx, releaseMemory, err = supportbudget.Default.Memory(ctx, size)
		if err != nil {
			releaseSlot()
			cancel()
			return ctx, nil, err
		}
	}
	limit := 200 // Existing server-side SUPPORT_UPLOAD_DAILY_MB fallback, shared now.
	if s.cfg != nil && s.cfg.SupportUploadDailyMB > 0 {
		limit = s.cfg.SupportUploadDailyMB
	}
	if int64(limit) > math.MaxInt64>>20 {
		release()
		return ctx, nil, fmt.Errorf("invalid support budget")
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	if err := s.repo.ReserveSupportIngress(ctx, actor, size, int64(limit)<<20, now); err != nil {
		release()
		return ctx, nil, err
	}
	return ctx, release, nil
}

func readSupportMedia(ctx context.Context, m *IncomingMedia) ([]byte, error) {
	if m == nil {
		return nil, nil
	}
	if m.Size <= 0 || m.Size > 20<<20 {
		return nil, fmt.Errorf("вложение должно содержать от 1 байта до 20 МБ")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var reader io.Reader = m.Reader
	if m.Open != nil {
		r, err := m.Open(ctx)
		if err != nil {
			return nil, err
		}
		if r == nil {
			return nil, fmt.Errorf("attachment reader unavailable")
		}
		defer r.Close()
		stop := context.AfterFunc(ctx, func() { _ = r.Close() })
		defer stop()
		reader = r
	}
	if reader == nil {
		return nil, fmt.Errorf("attachment reader unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data := make([]byte, int(m.Size))
	_, err := io.ReadFull(reader, data)
	if err != nil {
		return nil, err
	}
	var extra [1]byte
	n, e := reader.Read(extra[:])
	if n != 0 || (e != nil && e != io.EOF) {
		return nil, fmt.Errorf("attachment size mismatch")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}
