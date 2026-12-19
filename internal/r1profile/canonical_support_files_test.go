package r1profile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/backupmedia"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
)

func supportMultipart(f *canonicalAuthFixture, path, key, text, ticket, name string, data []byte, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	_ = writer.WriteField("text", text)
	if ticket != "" {
		_ = writer.WriteField("ticket_id", ticket)
	}
	part, _ := writer.CreateFormFile("file", name)
	_, _ = part.Write(data)
	_ = writer.Close()
	r := httptest.NewRequest("POST", path, &b)
	r.Host = "my.example.test"
	r.RemoteAddr = "support-file-" + uuid.NewString() + ":1234"
	r.Header.Set("Content-Type", writer.FormDataContentType())
	r.Header.Set("Idempotency-Key", key)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(w, r)
	return w
}
func supportFileMessage(t *testing.T, w *httptest.ResponseRecorder) supportdto.Message {
	t.Helper()
	require.Equal(t, 200, w.Code, w.Body.String())
	var sent struct {
		Message supportdto.Message `json:"message"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &sent))
	return sent.Message
}
func supportFileStore(t *testing.T, f *canonicalAuthFixture, cookie *http.Cookie) (*v1candidate.SupportStore, context.Context) {
	t.Helper()
	var owner, epoch string
	var revision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT id,revision FROM users WHERE telegram_id=679201`).Scan(&owner, &revision))
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner})
	ctx = context.WithValue(ctx, supportSessionKey{}, supportSession{owner: owner, hash: repository.SessionTokenDigest(cookie.Value), epoch: epoch, revision: revision, issued: f.now, expires: f.now.Add(time.Hour)})
	store, err := v1candidate.NewSupportStore(t.Context(), f.f.DB, canonicalSupportAuthority{f.auth.Now}, f.auth.Now)
	require.NoError(t, err)
	return store, ctx
}
func fileInput(data []byte) supportdto.FileInput {
	return supportdto.FileInput{Name: "diagnostic.txt", MIME: "text/plain", Hash: fmt.Sprintf("%x", sha256.Sum256(data)), Size: int64(len(data))}
}
func gcActor(ctx context.Context) context.Context {
	return actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "support-file-gc"})
}
func TestCanonicalSupportFilesSQLHTTPReplayOwnershipStaffAndCapabilities(t *testing.T) {
	t.Chdir(t.TempDir())
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 679201)
	data := []byte("diagnostic fixture")
	key := uuid.NewString()
	var wg sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 6)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- supportMultipart(f, "/api/user/support/messages", key, "", "", "diagnostic.txt", data, cookie)
		}()
	}
	wg.Wait()
	close(results)
	var m supportdto.Message
	for w := range results {
		if w.Code == 429 {
			w = supportMultipart(f, "/api/user/support/messages", key, "", "", "diagnostic.txt", data, cookie)
		}
		got := supportFileMessage(t, w)
		if m.ID == 0 {
			m = got
		} else {
			require.Equal(t, m, got)
		}
	}
	require.Equal(t, "document", m.MediaType)
	require.Equal(t, "diagnostic.txt", m.MediaFileName)
	require.Equal(t, int64(len(data)), m.MediaFileSize)
	var count int
	var charged int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM files`).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, f.f.DB.QueryRow(`SELECT staff_bytes FROM support_ingress_usage`).Scan(&charged))
	require.Equal(t, int64(len(data)), charged)
	for _, changed := range []struct {
		text, name string
		data       []byte
	}{{"changed", "diagnostic.txt", data}, {"", "changed.txt", data}, {"", "diagnostic.txt", []byte("different")}} {
		require.Equal(t, 409, supportMultipart(f, "/api/user/support/messages", key, changed.text, "", changed.name, changed.data, cookie).Code)
	}
	require.Equal(t, 409, f.request("POST", "/api/user/support/messages", supportBody("text", key, ""), cookie).Code)
	require.Equal(t, 401, f.request("GET", m.MediaFileID, "").Code)
	other, _ := f.mini(t, 679202)
	require.Equal(t, 403, f.request("GET", m.MediaFileID, "", other).Code)
	got := f.request("GET", m.MediaFileID, "", cookie)
	require.Equal(t, 200, got.Code, got.Body.String())
	require.Equal(t, data, got.Body.Bytes())
	require.Equal(t, "nosniff", got.Header().Get("X-Content-Type-Options"))
	require.Contains(t, got.Header().Get("Content-Disposition"), "attachment")
	head := f.request("HEAD", m.MediaFileID, "", cookie)
	require.Equal(t, 200, head.Code)
	require.Empty(t, head.Body.Bytes())
	staff, _ := supportStaffSecurityFixture(t, f, "moderator")
	require.Equal(t, 200, f.request("GET", m.MediaFileID, "", staff).Code)
	reply := supportFileMessage(t, supportMultipart(f, "/api/admin/support/reply", uuid.NewString(), "staff file", m.TicketID, "answer.txt", data, staff))
	require.Equal(t, 200, f.request("GET", reply.MediaFileID, "", cookie).Code)
	link := f.request("GET", m.MediaFileID+"?download=link", "", cookie)
	require.Equal(t, 200, link.Code, link.Body.String())
	var target struct {
		URL string `json:"url"`
	}
	require.NoError(t, json.Unmarshal(link.Body.Bytes(), &target))
	require.Equal(t, 200, f.request("GET", target.URL, "").Code)
	parsed, err := url.Parse(target.URL)
	require.NoError(t, err)
	ticket := parsed.Query().Get("ticket")
	require.Equal(t, 401, f.request("GET", reply.MediaFileID+"?download=1&ticket="+ticket, "").Code)
	require.Equal(t, 401, f.request("GET", m.MediaFileID+"?ticket="+ticket, "").Code)
	require.Equal(t, 401, f.request("GET", "/api/user/me", "", &http.Cookie{Name: "user_token", Value: ticket}).Code)
	invalid := *cookie
	invalid.Name = "admin_token"
	require.Equal(t, 401, f.request("GET", m.MediaFileID, "", cookie, &invalid).Code)
	policy := auth.RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: f.now.Add(-time.Minute), ClockSkewKnown: true}
	wrong, err := policy.IssueFileDownload(f.auth.Config.JWTUserSecret, strings.TrimPrefix(m.MediaFileID, "/api/files/"), f.now)
	require.NoError(t, err)
	require.Equal(t, 401, f.request("GET", m.MediaFileID+"?download=1&ticket="+wrong, "").Code)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true,revision=revision+1`)
	require.NoError(t, err)
	require.Equal(t, 503, f.request("GET", target.URL, "").Code)
}
func TestCanonicalSupportFilesSQLFailedWriteQuotaRetryAndGC(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 679201)
	store, ctx := supportFileStore(t, f, cookie)
	// One checked-out connection must suffice for the whole command, including nested SQL.
	f.f.DB.SetMaxOpenConns(1)
	raw := fileInput([]byte("test"))
	c := supportdto.Command{RequestID: uuid.NewString(), Text: "help"}
	prepare := func(context.Context) (supportdto.FileInput, error) { return raw, nil }
	var first supportdto.File
	_, err := store.SendFile(ctx, c, raw, 8, prepare, func(_ context.Context, f supportdto.File) error {
		first = f
		return errors.New("synthetic write failure")
	})
	require.Error(t, err)
	var state string
	require.NoError(t, f.f.DB.QueryRow(`SELECT state FROM files WHERE id=$1`, first.ID).Scan(&state))
	require.Equal(t, "staged", state)
	require.Equal(t, 403, f.request("GET", "/api/files/"+first.ID, "", cookie).Code)
	_, err = store.Send(ctx, supportdto.Command{RequestID: c.RequestID, Text: "text"})
	require.ErrorIs(t, err, v1candidate.ErrSupportConflict)
	m, err := store.SendFile(ctx, c, raw, 8, prepare, func(context.Context, supportdto.File) error { return nil })
	require.NoError(t, err)
	require.NotEqual(t, first.ID, m.FileID)
	replay, err := store.SendFile(ctx, c, raw, 8, func(context.Context) (supportdto.FileInput, error) { t.Error("replay prepared"); return raw, nil }, func(context.Context, supportdto.File) error { t.Error("replay wrote"); return nil })
	require.NoError(t, err)
	require.Equal(t, m, replay)
	_, err = store.SendFile(ctx, supportdto.Command{RequestID: uuid.NewString()}, raw, 8, prepare, func(context.Context, supportdto.File) error { t.Error("exceeded quota wrote"); return nil })
	require.ErrorIs(t, err, repository.ErrSupportRate)
	n, err := store.CollectFiles(gcActor(ctx), func(context.Context, supportdto.File) error { t.Error("grace-period deletion"); return nil })
	require.NoError(t, err)
	require.Zero(t, n)
	_, err = f.f.DB.Exec(`UPDATE files SET created_at=$1`, f.now.Add(-15*time.Minute))
	require.NoError(t, err)
	_, err = store.CollectFiles(ctx, func(context.Context, supportdto.File) error { return nil })
	require.ErrorIs(t, err, actor.ErrForbidden)
	n, err = store.CollectFiles(gcActor(ctx), func(_ context.Context, f supportdto.File) error {
		require.Equal(t, first.ID, f.ID)
		return errors.New("remove failed")
	})
	require.Error(t, err)
	require.Zero(t, n)
	n, err = store.CollectFiles(gcActor(ctx), func(_ context.Context, f supportdto.File) error { require.Equal(t, first.ID, f.ID); return nil })
	require.NoError(t, err)
	require.Equal(t, 1, n)
	var remaining int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM files WHERE id=$1 AND state='attached'`, m.FileID).Scan(&remaining))
	require.Equal(t, 1, remaining)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM support_file_requests`).Scan(&remaining))
	require.Equal(t, 1, remaining)
}
func TestCanonicalSupportFilesSQLMessageRollbackPhysicalCleanupAndRevocation(t *testing.T) {
	t.Chdir(t.TempDir())
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 679201)
	store, ctx := supportFileStore(t, f, cookie)
	_, err := f.f.DB.Exec(`CREATE FUNCTION reject_attachment() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.attachment_id IS NOT NULL THEN RAISE EXCEPTION 'synthetic message failure';END IF;RETURN NEW;END $$;CREATE TRIGGER reject_attachment BEFORE INSERT ON support_messages FOR EACH ROW EXECUTE FUNCTION reject_attachment()`)
	require.NoError(t, err)
	require.Equal(t, 503, supportMultipart(f, "/api/user/support/messages", uuid.NewString(), "", "", "file.txt", []byte("cleanup"), cookie).Code)
	var id, key, state string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id,object_ref,state FROM files`).Scan(&id, &key, &state))
	require.Equal(t, "staged", state)
	_, err = os.Stat("data/uploads/" + key)
	require.NoError(t, err)
	var messages int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM support_messages`).Scan(&messages))
	require.Zero(t, messages)
	_, err = f.f.DB.Exec(`UPDATE files SET created_at=$1`, f.now.Add(-15*time.Minute))
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`DROP TRIGGER reject_attachment ON support_messages;DROP FUNCTION reject_attachment()`)
	require.NoError(t, err)
	n, err := store.CollectFiles(gcActor(ctx), func(ctx context.Context, file supportdto.File) error { return os.Remove("data/uploads/" + file.Key) })
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_, err = os.Stat("data/uploads/" + key)
	require.True(t, os.IsNotExist(err))
	raw := fileInput([]byte("after write revoke"))
	c := supportdto.Command{RequestID: uuid.NewString()}
	_, err = store.SendFile(ctx, c, raw, 100, func(context.Context) (supportdto.FileInput, error) { return raw, nil }, func(context.Context, supportdto.File) error {
		_, e := f.f.DB.Exec(`INSERT INTO revoked_sessions(token_hash,expires_at) VALUES($1,$2)`, repository.SessionTokenDigest(cookie.Value), f.now.Add(time.Hour))
		return e
	})
	require.ErrorIs(t, err, actor.ErrForbidden)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM support_messages`).Scan(&messages))
	require.Zero(t, messages)
}
func TestCanonicalSupportFilesSQLBackupLeaseActiveUploadAndCancellation(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 679201)
	store, ctx := supportFileStore(t, f, cookie)
	raw := fileInput([]byte("active"))
	started := make(chan supportdto.File, 1)
	finish := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := store.SendFile(ctx, supportdto.Command{RequestID: uuid.NewString()}, raw, 100, func(context.Context) (supportdto.FileInput, error) { return raw, nil }, func(_ context.Context, file supportdto.File) error {
			started <- file
			<-finish
			return errors.New("interrupted write")
		})
		result <- err
	}()
	active := <-started
	_, err := f.f.DB.Exec(`UPDATE files SET created_at=$1 WHERE id=$2`, f.now.Add(-time.Hour), active.ID)
	require.NoError(t, err)
	var calls atomic.Int32
	n, err := store.CollectFiles(gcActor(ctx), func(context.Context, supportdto.File) error { calls.Add(1); return nil })
	require.NoError(t, err)
	require.Zero(t, n)
	require.Zero(t, calls.Load())
	// Online snapshots do not wait for active staged I/O and promise no staged bytes.
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, backupmedia.WithProtectedSnapshot(bounded, f.f.DB, func(ctx context.Context, tx *sql.Tx, _ backupmedia.ExportedSnapshot) error {
		refs, e := backupmedia.SnapshotMediaObjects(ctx, tx)
		require.Empty(t, refs["local"])
		return e
	}))
	close(finish)
	require.Error(t, <-result)
	held := make(chan struct{})
	release := make(chan struct{})
	backupDone := make(chan error, 1)
	go func() {
		backupDone <- backupmedia.WithProtectedSnapshot(bounded, f.f.DB, func(context.Context, *sql.Tx, backupmedia.ExportedSnapshot) error { close(held); <-release; return nil })
	}()
	<-held
	blocked, stop := context.WithTimeout(gcActor(ctx), 80*time.Millisecond)
	_, err = store.CollectFiles(blocked, func(context.Context, supportdto.File) error { calls.Add(1); return nil })
	stop()
	require.Error(t, err)
	require.Zero(t, calls.Load())
	close(release)
	require.NoError(t, <-backupDone)
	n, err = store.CollectFiles(gcActor(ctx), func(context.Context, supportdto.File) error { calls.Add(1); return nil })
	require.NoError(t, err)
	require.Equal(t, 1, n)
}

func TestCanonicalSupportFilesSQLRawAdmissionBoundsAndSnapshotHashes(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 679201)
	store, ctx := supportFileStore(t, f, cookie)
	raw := fileInput([]byte("raw size"))
	processed := fileInput([]byte("ok"))
	var prepares int
	c := supportdto.Command{RequestID: uuid.NewString()}
	prepare := func(context.Context) (supportdto.FileInput, error) { prepares++; return processed, nil }
	_, err := store.SendFile(ctx, c, raw, raw.Size-1, prepare, func(context.Context, supportdto.File) error { return nil })
	require.ErrorIs(t, err, repository.ErrSupportRate)
	require.Zero(t, prepares)
	m, err := store.SendFile(ctx, c, raw, raw.Size, prepare, func(context.Context, supportdto.File) error { return nil })
	require.NoError(t, err)
	require.Equal(t, 1, prepares)
	require.Equal(t, processed.Size, m.MediaFileSize)
	var charged int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT staff_bytes FROM support_ingress_usage`).Scan(&charged))
	require.Equal(t, raw.Size, charged)
	for _, bad := range []supportdto.FileInput{{Name: "../escape", MIME: raw.MIME, Hash: raw.Hash, Size: 1}, {Name: "x", MIME: "text/html", Hash: raw.Hash, Size: 1}, {Name: "x", MIME: raw.MIME, Hash: raw.Hash, Size: 0}, {Name: "x", MIME: raw.MIME, Hash: raw.Hash, Size: (20 << 20) + 1}, {Name: "x", MIME: raw.MIME, Hash: "bad", Size: 1}} {
		_, err = store.SendFile(ctx, supportdto.Command{RequestID: uuid.NewString()}, bad, 1<<30, prepare, func(context.Context, supportdto.File) error { return nil })
		require.ErrorIs(t, err, v1candidate.ErrSupportConflict)
	}
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, backupmedia.WithProtectedSnapshot(bounded, f.f.DB, func(ctx context.Context, tx *sql.Tx, _ backupmedia.ExportedSnapshot) error {
		refs, err := backupmedia.SnapshotMediaObjects(ctx, tx)
		require.NoError(t, err)
		require.Len(t, refs["local"], 1)
		require.Equal(t, "support/"+m.FileID, refs["local"][0].Key)
		require.Equal(t, processed.Hash, refs["local"][0].SHA256)
		require.Equal(t, processed.Size, refs["local"][0].Size)
		return nil
	}))
}

func TestCanonicalSupportFilesSQLCrossChannelBudgetOneActor(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 679201)
	store, httpContext := supportFileStore(t, f, cookie)
	p := actor.FromContext(httpContext)
	p.Channel = actor.Telegram
	telegramContext := actor.WithContext(httpContext, p)
	raw := fileInput(bytes.Repeat([]byte("a"), 256<<10))
	var accepted atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, 10)
	for _, ctx := range []context.Context{httpContext, telegramContext} {
		wg.Go(func() {
			<-start
			for range 5 {
				_, err := store.SendFile(ctx, supportdto.Command{RequestID: uuid.NewString()}, raw, 1<<20,
					func(context.Context) (supportdto.FileInput, error) { return raw, nil },
					func(context.Context, supportdto.File) error { return nil })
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
		require.ErrorIs(t, err, repository.ErrSupportRate)
	}
	require.EqualValues(t, 4, accepted.Load(), "HTTP and trusted Telegram port share one raw-byte budget")
	var used int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT staff_bytes FROM support_ingress_usage WHERE actor_key=$1 AND day=$2::date`, "user:"+p.ID, f.now.Format("2006-01-02")).Scan(&used))
	require.EqualValues(t, 1<<20, used)
}

func TestCanonicalSupportFilesSQLSilentStageDropNeverWritesObject(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 679201)
	store, ctx := supportFileStore(t, f, cookie)
	_, err := f.f.DB.Exec(`CREATE FUNCTION skip_support_file() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;CREATE TRIGGER skip_support_file BEFORE INSERT ON files FOR EACH ROW EXECUTE FUNCTION skip_support_file()`)
	require.NoError(t, err)
	raw := fileInput([]byte("durable staging required"))
	_, err = store.SendFile(ctx, supportdto.Command{RequestID: uuid.NewString()}, raw, 100, func(context.Context) (supportdto.FileInput, error) { return raw, nil }, func(context.Context, supportdto.File) error {
		t.Error("wrote an object without a staged row")
		return nil
	})
	require.ErrorIs(t, err, v1candidate.ErrSupportUnavailable)
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM files`).Scan(&count))
	require.Zero(t, count)
}
