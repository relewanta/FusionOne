package service

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"io"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/backupmedia"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/storage"
	"remnawave-fusion/internal/testutil"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type attachmentLab struct {
	svc     *SupportService
	db      *sql.DB
	user    uuid.UUID
	now     time.Time
	objects func() int
	backend string
}

func newAttachmentLab(t *testing.T, backend string) attachmentLab {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set; requires owned integration fixture")
	}
	t.Helper()
	require.Equal(t, "postgres://p012:p012-local-only@postgres:5432/fusion_p012?sslmode=disable&connect_timeout=3", os.Getenv("INTEGRATION_DATABASE_URL"))
	db := testutil.Postgres(t)
	t.Chdir(t.TempDir())
	cfg := &config.Config{SupportUploadDailyMB: 1}
	store, err := storage.NewManager(cfg)
	require.NoError(t, err)
	repo := repository.New(db)
	user := uuid.New()
	_, err = db.Exec(`INSERT INTO users(id) VALUES($1)`, user)
	require.NoError(t, err)
	require.NoError(t, repo.Settings.Set(context.Background(), "storage_backend", backend))
	require.NoError(t, repo.Settings.Set(context.Background(), "support_channel", "web"))
	require.NoError(t, repo.Ticket.Create(context.Background(), "shared", user))
	now := time.Date(2028, 2, 29, 23, 50, 0, 0, time.UTC)
	svc := NewSupportService(cfg, repo, store, func() time.Time { return now })
	objects := func() int {
		paths, err := filepath.Glob("data/uploads/support/*")
		require.NoError(t, err)
		return len(paths)
	}
	return attachmentLab{svc, db, user, now, objects, backend}
}

type attachmentSnapshotStore struct{ manager *storage.Manager }

func (s attachmentSnapshotStore) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.manager.OpenFile(ctx, "local", key)
}
func (s attachmentSnapshotStore) Put(ctx context.Context, object backupmedia.Object, r io.Reader) error {
	_, err := s.manager.UploadFile(ctx, "local", object.Key, r, object.Size, object.MIME)
	return err
}

func TestSupportAttachmentLifecycleLocal(t *testing.T) {
	for _, backend := range []string{"local"} {
		t.Run(backend, func(t *testing.T) {
			lab := newAttachmentLab(t, backend)
			svc, db, user, now := lab.svc, lab.db, lab.user, lab.now
			ctx := context.Background()
			data := []byte("%PDF-1.4\nsynthetic attachment")
			db.SetMaxOpenConns(1) // command must never require another pooled connection
			key := uuid.NewString()
			var wg sync.WaitGroup
			errs := make(chan error, 4)
			start := make(chan struct{})
			for range 4 {
				wg.Go(func() {
					<-start
					errs <- svc.ProcessWebUserMessage(ctx, user, "one", data, "test.pdf", "application/pdf", key)
				})
			}
			close(start)
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
			db.SetMaxOpenConns(20)
			require.Equal(t, 1, lab.objects())
			var count int
			require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM files WHERE support_state='attached'`).Scan(&count))
			require.Equal(t, 1, count)
			var existing string
			require.NoError(t, db.QueryRow(`SELECT id FROM files LIMIT 1`).Scan(&existing))
			meta, err := svc.repo.File.GetByID(ctx, existing)
			require.NoError(t, err)
			reader, err := svc.storage.OpenFile(ctx, backend, meta.StorageKey)
			require.NoError(t, err)
			got, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.NoError(t, reader.Close())
			require.Equal(t, data, got)
			require.Error(t, svc.ProcessWebUserMessage(ctx, user, "changed", data, "test.pdf", "application/pdf", key))
			require.Equal(t, 1, lab.objects())
			var opened atomic.Int32
			media := &IncomingMedia{Type: "document", FileName: "test.pdf", Identity: "fixture-file", Size: int64(len(data)), Open: func(context.Context) (io.ReadCloser, error) {
				opened.Add(1)
				return io.NopCloser(bytes.NewReader(data)), nil
			}}
			raw := &tele.Message{ID: 123, Chat: &tele.Chat{ID: 88}}
			start = make(chan struct{})
			errs = make(chan error, 3)
			for range 3 {
				wg.Go(func() {
					<-start
					errs <- svc.ProcessUserMessage(ctx, UserSupportMessageReq{SenderID: user, Text: "telegram", Media: media, RawMsg: raw})
				})
			}
			close(start)
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
			require.EqualValues(t, 1, opened.Load())
			require.Equal(t, 2, lab.objects())
			admin := &repository.AdminUser{Login: "fixture", PasswordHash: "unused", Role: "admin", Name: "Fixture", TelegramID: 77}
			require.NoError(t, svc.repo.AdminUser.Create(ctx, admin))
			staff := actor.WithContext(ctx, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(admin.ID), Role: admin.Role})
			request := ReplyRequest{TicketID: "shared", Text: "admin", Media: media, RequestID: uuid.NewString()}
			opened.Store(0)
			errs = make(chan error, 3)
			for range 3 {
				wg.Go(func() { errs <- svc.ReplyToTicket(staff, request) })
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
			require.EqualValues(t, 1, opened.Load())
			require.Equal(t, 3, lab.objects())
			require.NoError(t, svc.repo.Settings.Set(ctx, "support_channel", "both"))
			require.NoError(t, svc.repo.Ticket.UpdateThreadID(ctx, "shared", 17))
			topic := *media
			topic.RequestID = uuid.NewString()
			tg := actor.WithContext(ctx, actor.Principal{Kind: actor.Staff, Channel: actor.Telegram, ID: strconv.Itoa(admin.ID), Role: admin.Role})
			opened.Store(0)
			for range 2 {
				require.NoError(t, svc.HandleAdminTopicMessage(tg, 17, 77, "untrusted name", "topic", "", &topic))
			}
			require.EqualValues(t, 1, opened.Load())
			require.Equal(t, 4, lab.objects())
			// Fail the real message transaction after a successful object upload.
			_, err = db.Exec(`CREATE FUNCTION reject_test_message() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic message failure'; END $$; CREATE TRIGGER reject_message BEFORE INSERT ON ticket_messages FOR EACH ROW EXECUTE FUNCTION reject_test_message()`)
			require.NoError(t, err)
			require.Error(t, svc.ProcessWebUserMessage(ctx, user, "fail", data, "test.pdf", "application/pdf", uuid.NewString()))
			require.Equal(t, 4, lab.objects())
			require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&count))
			require.Equal(t, 4, count)
			_, err = db.Exec(`DROP TRIGGER reject_message ON ticket_messages`)
			require.NoError(t, err)
			// A cancelled response after a committed message must preserve its object.
			var attached string
			require.NoError(t, db.QueryRow(`SELECT id FROM files WHERE support_state='attached' LIMIT 1`).Scan(&attached))
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			svc.compensateSupportFile(cancelled, attached)
			require.Equal(t, 4, lab.objects())
			// Cancellation before attachment uses a fresh bounded compensation context.
			loose, err := svc.saveFileBytes(ctx, data, "application/pdf", "cancel.pdf")
			require.NoError(t, err)
			svc.compensateSupportFile(cancelled, loose)
			require.Equal(t, 4, lab.objects())
			// Crash after object write but before ready: durable intent enables exact-boundary GC.
			orphan := &repository.File{ID: uuid.NewString(), OriginalFilename: "crash.pdf", MimeType: "application/pdf", Size: int64(len(data)), StorageBackend: backend, StorageKey: "support/" + uuid.NewString() + ".pdf"}
			require.NoError(t, svc.repo.StageSupportFile(ctx, orphan, now.Add(-15*time.Minute)))
			_, err = svc.storage.UploadFile(ctx, backend, orphan.StorageKey, bytes.NewReader(data), int64(len(data)), "application/pdf")
			require.NoError(t, err)
			// Missing object intent is also collectible; deletion is idempotent.
			missing := *orphan
			missing.ID = uuid.NewString()
			missing.StorageKey = "support/" + uuid.NewString() + ".pdf"
			require.NoError(t, svc.repo.StageSupportFile(ctx, &missing, now.Add(-15*time.Minute)))
			pin, err := svc.saveFileBytes(ctx, data, "application/pdf", "backup.pdf")
			require.NoError(t, err)
			backup := uuid.New()
			require.NoError(t, svc.repo.HoldSupportFiles(ctx, backup, []string{pin}))
			require.NoError(t, svc.repo.HoldSupportFiles(ctx, backup, []string{pin}))
			require.NoError(t, db.QueryRow(`SELECT backup_hold_count FROM files WHERE id=$1`, pin).Scan(&count))
			require.Equal(t, 1, count)
			{
				objects, err := backupmedia.SnapshotObjects(ctx, db)
				require.NoError(t, err)
				require.Len(t, objects, 5, "unfinished/missing-object staging must not break a snapshot")
				var archive bytes.Buffer
				require.NoError(t, backupmedia.Export(ctx, objects, attachmentSnapshotStore{svc.storage}, &archive))
				index, err := backupmedia.Inspect(bytes.NewReader(archive.Bytes()))
				require.NoError(t, err)
				require.Len(t, index, 5)
			}

			require.NoError(t, svc.SweepSupportOrphans(ctx, now.Add(-time.Microsecond)))
			require.Equal(t, 6, lab.objects(), "grace start/end must not overlap")
			require.NoError(t, svc.SweepSupportOrphans(ctx, now))
			require.Equal(t, 5, lab.objects())
			require.NoError(t, svc.SweepSupportOrphans(ctx, now.Add(16*time.Minute)))
			require.Equal(t, 5, lab.objects(), "attached and backup-held survive expired grace")
			// GC cannot overtake an uncommitted backup hold: the same row is locked.
			racing, err := svc.saveFileBytes(ctx, data, "application/pdf", "racing.pdf")
			require.NoError(t, err)
			racingBackup := uuid.New()
			lock, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer lock.Rollback()
			var id string
			require.NoError(t, lock.QueryRow(`SELECT id FROM files WHERE id=$1 FOR UPDATE`, racing).Scan(&id))
			_, err = lock.Exec(`INSERT INTO support_file_backup_holds(backup_id,file_id) VALUES($1,$2)`, racingBackup, racing)
			require.NoError(t, err)
			bounded, cancelGC := context.WithTimeout(ctx, 2*time.Second)
			require.NoError(t, svc.SweepSupportOrphans(bounded, now.Add(time.Hour)))
			cancelGC()
			require.Equal(t, 6, lab.objects())
			require.NoError(t, lock.Commit())
			require.NoError(t, svc.SweepSupportOrphans(ctx, now.Add(time.Hour)))
			require.Equal(t, 6, lab.objects())
			require.NoError(t, svc.repo.ReleaseSupportFiles(ctx, racingBackup))
			require.NoError(t, svc.SweepSupportOrphans(ctx, now.Add(time.Hour)))
			require.Equal(t, 5, lab.objects())
			require.NoError(t, svc.repo.ReleaseSupportFiles(ctx, backup))
			require.NoError(t, svc.SweepSupportOrphans(ctx, now.Add(time.Hour)))
			require.Equal(t, 4, lab.objects())
			// Explicit old retention cannot override committed references either.
			_, err = db.Exec(`UPDATE files SET created_at=NOW()-INTERVAL '2 days' WHERE support_state='attached'`)
			require.NoError(t, err)
			require.NoError(t, svc.repo.Settings.Set(ctx, "support_media_max_days", "1"))
			require.NoError(t, svc.CleanupMedia(ctx))
			require.Equal(t, 4, lab.objects())
			require.NoError(t, svc.repo.Ticket.UpdateStatus(ctx, "shared", "closed"))
			require.NoError(t, svc.ProcessWebUserMessage(ctx, user, "one", data, "test.pdf", "application/pdf", key))
			require.Equal(t, 4, lab.objects())
			var bytesUsed int64
			require.NoError(t, db.QueryRow(`SELECT bytes FROM support_upload_usage WHERE user_id=$1 AND day='2028-02-29'`, user).Scan(&bytesUsed))
			require.EqualValues(t, 3*len(data), bytesUsed, "one Web + one Telegram + rejected message attempt; replay does not recharge")
			t.Logf("%s: concurrent replay, message failure, cancellation, crash journal, UTC grace boundary, attached/backup-held GC preservation PASS", backend)
		})
	}
}

func TestSupportAttachmentDeleteRetryLocal(t *testing.T) {
	lab := newAttachmentLab(t, "local")
	svc := lab.svc
	ctx := context.Background()
	id, err := svc.saveFileBytes(ctx, []byte("test"), "text/plain", "retry.txt")
	require.NoError(t, err)
	_, err = svc.repo.RemoveUnreferencedSupportFile(ctx, id, nil, func(repository.File) error { return fmt.Errorf("synthetic storage outage") })
	require.Error(t, err)
	file, err := svc.repo.File.GetByID(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, file)
	require.Equal(t, 1, lab.objects())
	require.NoError(t, svc.SweepSupportOrphans(ctx, lab.now.Add(15*time.Minute)))
	require.Zero(t, lab.objects())
	_, err = svc.repo.File.GetByID(ctx, id)
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestSupportAttachmentUploadFailureRetainsJournal(t *testing.T) {
	lab := newAttachmentLab(t, "local")
	svc := lab.svc
	ctx := context.Background()
	data := []byte("late synthetic upload")
	require.NoError(t, os.Rename("data/uploads", "data/uploads.saved"))
	require.NoError(t, os.WriteFile("data/uploads", []byte("block directory open"), 0600))
	restored := false
	defer func() {
		if !restored {
			_ = os.Remove("data/uploads")
			_ = os.Rename("data/uploads.saved", "data/uploads")
		}
	}()
	_, err := svc.saveFileBytes(ctx, data, "text/plain", "late.txt")
	require.Error(t, err)
	require.NoError(t, os.Remove("data/uploads"))
	require.NoError(t, os.Rename("data/uploads.saved", "data/uploads"))
	restored = true
	var id, state string
	require.NoError(t, lab.db.QueryRow(`SELECT id,support_state FROM files`).Scan(&id, &state))
	require.Equal(t, "staged", state)
	meta, err := svc.repo.File.GetByID(ctx, id)
	require.NoError(t, err)
	// Simulate a write arriving after the caller saw failure. The journal remains
	// discoverable until grace, so a late object cannot escape the orphan scan.
	_, err = svc.storage.UploadFile(ctx, "local", meta.StorageKey, bytes.NewReader(data), int64(len(data)), "text/plain")
	require.NoError(t, err)
	require.NoError(t, svc.SweepSupportOrphans(ctx, lab.now.Add(15*time.Minute-time.Microsecond)))
	require.Equal(t, 1, lab.objects())
	require.NoError(t, svc.SweepSupportOrphans(ctx, lab.now.Add(15*time.Minute)))
	require.Zero(t, lab.objects())
}

func TestSupportAttachmentRevokedReplayDenied(t *testing.T) {
	lab := newAttachmentLab(t, "local")
	db, svc := lab.db, lab.svc
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	admin := &repository.AdminUser{Login: "replay-fixture", PasswordHash: "unused", Role: "admin", Name: "Fixture", TelegramID: 77}
	require.NoError(t, svc.repo.AdminUser.Create(ctx, admin))
	staff := actor.WithContext(ctx, actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(admin.ID), Role: admin.Role})
	key := uuid.NewString()
	lockKey := "admin:" + strconv.Itoa(admin.ID) + ":" + key
	blocker, err := db.Conn(ctx)
	require.NoError(t, err)
	defer blocker.Close()
	_, err = blocker.ExecContext(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, lockKey)
	require.NoError(t, err)
	fp := supportFingerprint("shared:same", nil)
	require.NoError(t, svc.repo.Ticket.CreateMessage(ctx, &repository.TicketMessage{TicketID: "shared", SenderType: "admin", SenderID: strconv.Itoa(admin.ID), Text: "same", RequestKey: key, RequestFingerprint: fp}))
	result := make(chan error, 1)
	go func() {
		result <- svc.ReplyToTicket(staff, ReplyRequest{TicketID: "shared", Text: "same", RequestID: key})
	}()
	require.Eventually(t, func() bool {
		var n int
		err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT pg_advisory_lock%'`).Scan(&n)
		return err == nil && n > 0
	}, 2*time.Second, 10*time.Millisecond)
	_, err = db.ExecContext(ctx, `UPDATE admin_users SET role='viewer' WHERE id=$1`, admin.ID)
	require.NoError(t, err)
	_, err = blocker.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, lockKey)
	require.NoError(t, err)
	require.ErrorIs(t, <-result, actor.ErrForbidden, "role revoked while waiting must reject even an already committed matching replay")
}

func TestSupportAttachmentRetentionHonorsActiveGrace(t *testing.T) {
	lab := newAttachmentLab(t, "local")
	svc := lab.svc
	ctx := context.Background()
	data := bytes.Repeat([]byte("a"), 2<<20)
	_, err := svc.saveFileBytes(ctx, data, "text/plain", "ready.txt")
	require.NoError(t, err)
	staged := &repository.File{ID: uuid.NewString(), OriginalFilename: "pending.txt", MimeType: "text/plain", Size: int64(len(data)), StorageBackend: "local", StorageKey: "support/" + uuid.NewString() + ".txt"}
	require.NoError(t, svc.repo.StageSupportFile(ctx, staged, lab.now))
	_, err = svc.storage.UploadFile(ctx, "local", staged.StorageKey, bytes.NewReader(data), int64(len(data)), "text/plain")
	require.NoError(t, err)
	require.NoError(t, svc.repo.Settings.Set(ctx, "support_media_max_size_mb", "1"))
	require.NoError(t, svc.CleanupMedia(ctx))
	require.Equal(t, 2, lab.objects(), "size cap cannot delete an active staging/ready intent before grace")
	svc.now = func() time.Time { return lab.now.Add(15 * time.Minute) }
	require.NoError(t, svc.CleanupMedia(ctx))
	require.Zero(t, lab.objects())
}
