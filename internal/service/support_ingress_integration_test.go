package service

import (
	"bytes"
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"io"
	"os"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/storage"
	"remnawave-fusion/internal/supportbudget"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func supportIngressLab(t *testing.T) (*SupportService, uuid.UUID) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set; requires owned integration fixture")
	}
	t.Helper()
	require.Contains(t, []string{"postgres://p011:p011-local-only@postgres:5432/fusion_p011?sslmode=disable&connect_timeout=3", "postgres://p012:p012-local-only@postgres:5432/fusion_p012?sslmode=disable&connect_timeout=3"}, os.Getenv("INTEGRATION_DATABASE_URL"))
	db := bypassTestDB(t)
	t.Chdir(t.TempDir())
	store, err := storage.NewManager(&config.Config{})
	require.NoError(t, err)
	repo := repository.New(db)
	user := uuid.New()
	_, err = db.Exec(`INSERT INTO users(id) VALUES($1);`, user)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO settings(key,value) VALUES('support_channel','web') ON CONFLICT(key) DO UPDATE SET value='web'`)
	require.NoError(t, err)
	require.NoError(t, repo.Ticket.Create(context.Background(), "shared", user))
	svc := NewSupportService(&config.Config{SupportUploadDailyMB: 1}, repo, store)
	svc.now = func() time.Time { return time.Date(2028, 2, 29, 23, 59, 59, 0, time.UTC) }
	return svc, user
}
func TestSupportIngressConcurrentWebAndUnpaidTelegram(t *testing.T) {
	svc, user := supportIngressLab(t)
	ctx := context.Background()
	data := bytes.Repeat([]byte("a"), 256<<10)
	var accepted, opened atomic.Int32
	start := make(chan struct{})
	errs := make(chan error, 10)
	var wg sync.WaitGroup
	for channel := range 2 {
		wg.Go(func() {
			<-start
			for range 5 {
				var err error
				if channel == 0 {
					err = svc.ProcessWebUserMessage(ctx, user, "file", data, "test.txt", "text/plain")
				} else {
					err = svc.ProcessUserMessage(ctx, UserSupportMessageReq{SenderID: user, Text: "file", Media: &IncomingMedia{Type: "document", Size: int64(len(data)), FileName: "test.txt", Open: func(context.Context) (io.ReadCloser, error) {
						opened.Add(1)
						return io.NopCloser(bytes.NewReader(data)), nil
					}}})
				}
				if err == nil {
					accepted.Add(1)
				} else {
					errs <- err
				}
			}
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.ErrorIs(t, err, repository.ErrSupportUploadQuota)
	}
	require.EqualValues(t, 4, accepted.Load())
	require.LessOrEqual(t, opened.Load(), int32(4))
	var used int64
	require.NoError(t, svc.repo.DB().QueryRow(`SELECT bytes FROM support_upload_usage WHERE user_id=$1 AND day='2028-02-29'`, user).Scan(&used))
	require.EqualValues(t, 1<<20, used)
	var count int
	require.NoError(t, svc.repo.DB().QueryRow(`SELECT COUNT(*) FROM ticket_messages`).Scan(&count))
	require.Equal(t, 4, count)
	require.Zero(t, supportbudget.Default.UsedMemory())
}
func TestSupportIngressErrorsCancelAndNoUnlimitedActor(t *testing.T) {
	svc, user := supportIngressLab(t)
	ctx := context.Background()
	for range 6 {
		err := svc.ProcessUserMessage(ctx, UserSupportMessageReq{SenderID: user, Media: &IncomingMedia{Size: 1, Open: func(context.Context) (io.ReadCloser, error) { return nil, errors.New("download failed") }}})
		require.ErrorContains(t, err, "download failed")
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	called := false
	err := svc.ProcessUserMessage(ctx, UserSupportMessageReq{SenderID: user, Media: &IncomingMedia{Size: 1, Open: func(context.Context) (io.ReadCloser, error) { called = true; return nil, errors.New("unreachable") }}})
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, called)
	err = svc.ProcessUserMessage(context.Background(), UserSupportMessageReq{Media: &IncomingMedia{Size: 1, Open: func(context.Context) (io.ReadCloser, error) { called = true; return nil, errors.New("unreachable") }}})
	require.Error(t, err)
	require.False(t, called)
	for range 4 {
		_, release, e := supportbudget.Default.Slot(context.Background())
		require.NoError(t, e)
		defer release()
	}
	require.Zero(t, supportbudget.Default.UsedMemory())
}
