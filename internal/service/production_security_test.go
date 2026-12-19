package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/storage"
)

func signedMiniAppData(token, user string) url.Values {
	date := strconv.FormatInt(int64(1800000000), 10)
	key := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = key.Write([]byte(token))
	mac := hmac.New(sha256.New, key.Sum(nil))
	_, _ = fmt.Fprintf(mac, "auth_date=%s\nuser=%s", date, user)
	return url.Values{"auth_date": {date}, "user": {user}, "hash": {hex.EncodeToString(mac.Sum(nil))}}
}

func TestAttachmentInsertFailureRemovesUploadedObject(t *testing.T) {
	db := bypassTestDB(t)
	t.Chdir(t.TempDir())
	manager, err := storage.NewManager(&config.Config{})
	require.NoError(t, err)
	_, err = db.Exec(`ALTER TABLE files ADD CONSTRAINT reject_new_files CHECK(FALSE) NOT VALID`)
	require.NoError(t, err)
	support := NewSupportService(&config.Config{}, repository.New(db), manager)
	_, err = support.saveFileBytes(context.Background(), []byte("%PDF-1.4\nattachment"), "application/pdf", "example.pdf")
	require.Error(t, err)
	objects, err := filepath.Glob("data/uploads/support/*")
	require.NoError(t, err)
	require.Empty(t, objects, "a failed metadata insert must not leak an orphan object")
}

func TestTelegramLinkHasOneSuccessfulRedeemer(t *testing.T) {
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if addr == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set")
	}
	repo := repository.New(bypassTestDB(t))
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	ctx := context.Background()
	primary, err := repo.User.EnsureUserEmail(ctx, "owner@example.test")
	require.NoError(t, err)
	svc := NewAccountLinkService(repo, sm, &integrationVPN{}, nil)
	token, err := svc.GenerateTelegramLinkToken(ctx, primary.ID)
	require.NoError(t, err)
	start := make(chan struct{})
	var workers sync.WaitGroup
	var successes atomic.Int32
	for i := range 16 {
		workers.Go(func() {
			<-start
			if _, err := svc.ProcessTelegramLink(ctx, token, int64(100000+i), "preview"); err == nil {
				successes.Add(1)
			}
		})
	}
	close(start)
	workers.Wait()
	require.EqualValues(t, 1, successes.Load())
	require.EqualValues(t, 0, sm.Client().Exists(ctx, "tg_link:"+token).Val())
}

type failedEmailLookup struct {
	repository.UserRepository
	mutated bool
}

func (repo *failedEmailLookup) GetByEmail(context.Context, string) (*repository.User, error) {
	return nil, errors.New("database temporarily unavailable")
}

func (repo *failedEmailLookup) LinkEmail(context.Context, uuid.UUID, string) error {
	repo.mutated = true
	return nil
}

func TestEmailLookupFailureCannotTurnIntoIdentityMutation(t *testing.T) {
	users := &failedEmailLookup{}
	svc := NewAccountLinkService(&repository.Repository{User: users}, nil, nil, nil)
	_, err := svc.ProcessEmailLink(context.Background(), uuid.New(), "user@example.test")
	require.Error(t, err)
	require.False(t, users.mutated)
}

func TestMergeRejectsDifferentIdentitiesWithoutDeletingAccounts(t *testing.T) {
	for _, kind := range []string{"email", "telegram"} {
		t.Run(kind, func(t *testing.T) {
			db := bypassTestDB(t)
			repo := repository.New(db)
			ctx := context.Background()
			p, s := uuid.New(), uuid.New()
			var err error
			if kind == "email" {
				_, err = db.Exec(`INSERT INTO users(id,email) VALUES($1,'first@example.test'),($2,'second@example.test')`, p, s)
			} else {
				_, err = db.Exec(`INSERT INTO users(id,telegram_id) VALUES($1,100001),($2,100002)`, p, s)
			}
			require.NoError(t, err)
			err = repo.WithTx(ctx, func(tx *repository.Repository) error { return tx.User.MergeAccounts(ctx, p, s) })
			require.ErrorIs(t, err, repository.ErrIdentityConflict)
			var count int
			require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM users WHERE id IN ($1,$2)`, p, s).Scan(&count))
			require.Equal(t, 2, count)
		})
	}
}

func TestMiniAppRejectsUnconfiguredBotAndInvalidIdentity(t *testing.T) {
	for _, tc := range []struct{ name, token, user string }{
		{"empty bot token", "", `{"id":12345}`},
		{"blank bot token", " ", `{"id":12345}`},
		{"missing identity", "test-only-token", `{}`},
		{"zero identity", "test-only-token", `{"id":0}`},
		{"negative identity", "test-only-token", `{"id":-12345}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user, err := (&AuthService{telegramExchangeTTL: 5 * time.Minute, telegramNow: func() time.Time { return time.Unix(1800000000, 0) }}).ValidateTelegramWebAppData(signedMiniAppData(tc.token, tc.user).Encode(), tc.token)
			require.Error(t, err)
			require.Nil(t, user)
		})
	}
	t.Run("valid identity", func(t *testing.T) {
		user, err := (&AuthService{telegramExchangeTTL: 5 * time.Minute, telegramNow: func() time.Time { return time.Unix(1800000000, 0) }}).ValidateTelegramWebAppData(signedMiniAppData("test-only-token", `{"id":12345}`).Encode(), "test-only-token")
		require.NoError(t, err)
		require.EqualValues(t, 12345, user.ID)
	})
	t.Run("duplicate hash", func(t *testing.T) {
		data := signedMiniAppData("test-only-token", `{"id":12345}`)
		data.Add("hash", data.Get("hash"))
		_, err := (&AuthService{telegramExchangeTTL: 5 * time.Minute, telegramNow: func() time.Time { return time.Unix(1800000000, 0) }}).ValidateTelegramWebAppData(data.Encode(), "test-only-token")
		require.Error(t, err)
	})
}

func TestTelegramLinkCanRetryAfterDatabaseFailure(t *testing.T) {
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if addr == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set")
	}
	db := bypassTestDB(t)
	repo := repository.New(db)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	ctx := context.Background()
	primary, err := repo.User.EnsureUserEmail(ctx, uuid.NewString()+"@example.test")
	require.NoError(t, err)
	svc := NewAccountLinkService(repo, sm, &integrationVPN{}, nil)
	token, err := svc.GenerateTelegramLinkToken(ctx, primary.ID)
	require.NoError(t, err)
	t.Cleanup(func() { sm.Client().Del(ctx, "tg_link:"+token) })
	_, err = db.Exec(`CREATE FUNCTION reject_identity_link() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'simulated storage failure'; END $$; CREATE TRIGGER reject_identity_link BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION reject_identity_link()`)
	require.NoError(t, err)
	_, err = svc.ProcessTelegramLink(ctx, token, 987654321, "preview")
	require.Error(t, err)
	_, err = db.Exec(`DROP TRIGGER reject_identity_link ON users`)
	require.NoError(t, err)
	_, err = svc.ProcessTelegramLink(ctx, token, 987654321, "preview")
	require.NoError(t, err, "a failed transaction must not destroy the one-time link")
	linked, err := repo.User.GetByTelegramID(ctx, 987654321)
	require.NoError(t, err)
	require.Equal(t, primary.ID, linked.ID)
	_, err = svc.ProcessTelegramLink(ctx, token, 987654322, "another-user")
	require.ErrorIs(t, err, ErrInvalidLinkToken)
}

func TestLinkingCannotOverwriteAnExistingIdentity(t *testing.T) {
	for _, kind := range []string{"email", "telegram"} {
		t.Run(kind, func(t *testing.T) {
			db := bypassTestDB(t)
			repo := repository.New(db)
			ctx := context.Background()
			if kind == "email" {
				u, err := repo.User.EnsureUserEmail(ctx, "original@example.test")
				require.NoError(t, err)
				err = repo.User.LinkEmail(ctx, u.ID, "replacement@example.test")
				require.Error(t, err)
				u, err = repo.User.GetByID(ctx, u.ID)
				require.NoError(t, err)
				require.Equal(t, "original@example.test", u.Email.String)
			} else {
				u, err := repo.User.EnsureUserTelegram(ctx, 12345, "original")
				require.NoError(t, err)
				err = repo.User.LinkTelegram(ctx, u.ID, 67890, "replacement")
				require.Error(t, err)
				u, err = repo.User.GetByID(ctx, u.ID)
				require.NoError(t, err)
				require.EqualValues(t, 12345, u.TelegramID.Int64)
			}
		})
	}
}
