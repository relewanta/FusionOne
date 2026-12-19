package r1profile

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/storage"
	"strconv"
	"testing"
	"time"
)

const matrixKey = "synthetic-dump-restore-same-signing-key"
const matrixPrivateFile = "matrix-private-file"

var matrixBytes = []byte("private bytes retained across database snapshot restore")

type matrixFileProof struct {
	miniBot                      *matrixMiniBot
	mfaKeys                      *auth.MFAKeyring
	mfaCipher                    map[int]string
	quotaBefore                  string
	primary                      *sql.DB
	repo                         *repository.Repository
	reader                       *v1candidate.RestoreSessionReader
	now                          time.Time
	owner                        uuid.UUID
	oldUser, oldAdmin, oldNative string
	oldEpoch, lastEpoch          string
	database, primarySchema      string
	legacyDatabase, schema       string
	handler                      http.Handler
}

func matrixPhase(t *testing.T, p *matrixFileProof, phase string) {
	t.Helper()
	require.Equal(t, "owned-disposable-only", os.Getenv("R1_DUMP_RESTORE_MATRIX"))
	readyPath := "/tmp/fusion-r1-matrix-" + phase + ".ready"
	if err := os.Remove(readyPath); err != nil && !os.IsNotExist(err) {
		require.NoError(t, err)
	}
	raw, err := json.Marshal(map[string]string{"phase": phase, "candidate_database": p.database, "primary_schema": p.primarySchema, "legacy_database": p.legacyDatabase, "legacy_schema": p.schema})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("/tmp/fusion-r1-matrix-request.json", raw, 0600))
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		response, err := os.ReadFile(readyPath)
		if err == nil {
			require.Equal(t, "PASS", string(response))
			return
		}
		require.True(t, os.IsNotExist(err), "unexpected matrix control error")
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("owned snapshot controller deadline")
		}
	}
}
func matrixSnapshot(t *testing.T, primary *sql.DB, repo *repository.Repository, reader *v1candidate.RestoreSessionReader, now time.Time, epoch, owner string, adminID int, extended ...bool) *matrixFileProof {
	t.Helper()
	p := &matrixFileProof{primary: primary, repo: repo, reader: reader, now: now, owner: uuid.MustParse(owner), oldEpoch: epoch, lastEpoch: epoch}
	var err error
	p.mfaKeys, err = auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))})
	require.NoError(t, err)
	p.mfaCipher = map[int]string{}
	admins, e := repo.AdminUser.ListAll(t.Context())
	require.NoError(t, e)
	for _, a := range admins {
		m, e := repo.AdminMFA(t.Context(), a.ID)
		require.NoError(t, e)
		if m == nil || !m.Enabled {
			continue
		}
		ciphertext, e := p.mfaKeys.Encrypt(strconv.Itoa(a.ID), "JBSWY3DPEHPK3PXP")
		require.NoError(t, e)
		_, e = repo.DB().Exec(`UPDATE admin_mfa SET secret=$2 WHERE admin_id=$1`, a.ID, ciphertext)
		require.NoError(t, e)
		p.mfaCipher[a.ID] = ciphertext
	}
	// Synthetic nonpaid history is an existing schema fixture, not runtime grant
	// authority or a new price/free-GB offer. Nonzero used/remaining bytes survive.
	_, err = primary.Exec(`INSERT INTO bypass_grants(id,user_id,source_kind,source_ref,credited_bytes,allocated_used_bytes,refunded_unused_bytes,actor,reason) VALUES($1,$2,'operator','restore-fixture',10000000000,1750000000,0,'fixture','synthetic_not_runtime_authority')`, uuid.NewString(), owner)
	require.NoError(t, err)
	_, err = primary.Exec(`INSERT INTO bypass_accounts(user_id,credited_bytes,billable_used_bytes,raw_highwater,effective_highwater,counter_offset,counter_epoch,quota_generation,applied_state,billable_ceiling) VALUES($1,10000000000,1750000000,1750000000,1750000000,0,1,1,'unknown',10000000000)`, owner)
	require.NoError(t, err)
	require.NoError(t, primary.QueryRow(`SELECT jsonb_build_object('accounts',(SELECT jsonb_agg(to_jsonb(b)) FROM bypass_accounts b),'grants',(SELECT jsonb_agg(to_jsonb(g)) FROM bypass_grants g))::text`).Scan(&p.quotaBefore))
	require.NoError(t, primary.QueryRow(`SELECT current_database()`).Scan(&p.database))
	require.NoError(t, primary.QueryRow(`SELECT current_schema()`).Scan(&p.primarySchema))
	require.NoError(t, repo.DB().QueryRow(`SELECT current_database()`).Scan(&p.legacyDatabase))
	require.NoError(t, repo.DB().QueryRow(`SELECT current_schema()`).Scan(&p.schema))
	_, err = primary.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1 WHERE singleton`, now.Add(-time.Minute))
	require.NoError(t, err)
	policy, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.NoError(t, policy.TelegramFresh(now.Add(-10*time.Second), now), "assertion was fresh before the snapshot")
	p.oldUser, err = policy.IssueUser(matrixKey, p.owner, "", now, time.Hour)
	require.NoError(t, err)
	p.oldAdmin, err = policy.IssueAdmin(matrixKey, adminID, "password", "admin", now, time.Hour)
	require.NoError(t, err)
	p.oldNative, err = policy.IssueFileDownload(matrixKey, matrixPrivateFile, now)
	require.NoError(t, err)
	t.Chdir(t.TempDir())
	cfg := &config.Config{JWTAdminSecret: matrixKey, JWTUserSecret: matrixKey}
	manager, err := storage.NewManager(cfg)
	require.NoError(t, err)
	_, err = manager.UploadFile(t.Context(), "local", "support/matrix.png", bytes.NewReader(matrixBytes), int64(len(matrixBytes)), "image/png")
	require.NoError(t, err)
	require.NoError(t, repo.File.Create(t.Context(), &repository.File{ID: matrixPrivateFile, OriginalFilename: "matrix.png", MimeType: "image/png", StorageBackend: "local", StorageKey: "support/matrix.png", Size: int64(len(matrixBytes))}))
	require.NoError(t, repo.Ticket.Create(t.Context(), "matrix-ticket", p.owner))
	require.NoError(t, repo.Ticket.CreateMessage(t.Context(), &repository.TicketMessage{TicketID: "matrix-ticket", SenderType: "user", SenderID: owner, MediaType: "photo", MediaFileID: matrixPrivateFile}))
	sm := state.New(os.Getenv("INTEGRATION_REDIS_ADDR"))
	t.Cleanup(func() { _ = sm.Client().Close() })
	otp, err := service.NewRestoreOTP(service.NewAuthService(repo, sm, &assemblyOTP{}, nil), reader, func() time.Time { return p.now })
	require.NoError(t, err)
	w := web.NewHandler(cfg, repo, nil, nil, nil, sm, nil, manager, nil)
	w, err = w.WithR1RestoreSessions(reader, otp, func() time.Time { return p.now })
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/files/{id}", w.HandleGetFile)
	gate, err := middleware.RestoreSessionGate(reader, matrixKey, matrixKey, func() time.Time { return p.now })
	require.NoError(t, err)
	p.handler = gate(middleware.SecurityRestrictions(repo, matrixKey, matrixKey)(mux))
	result := matrixFileRequest(p, "user_token", p.oldUser, "")
	require.Equal(t, 200, result.Code, result.Body.String())
	require.Equal(t, matrixBytes, result.Body.Bytes())
	result = matrixFileRequest(p, "", "", "?download=1&ticket="+p.oldNative)
	require.Equal(t, 200, result.Code, result.Body.String())
	if len(extended) > 0 && extended[0] {
		p.miniBot = matrixMiniBotSnapshot(t, p)
	}
	matrixPhase(t, p, "snapshot")
	return p
}
func matrixFileRequest(p *matrixFileProof, name, token, query string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("GET", "/api/files/"+matrixPrivateFile+query, nil)
	if name != "" {
		request.AddCookie(&http.Cookie{Name: name, Value: token})
	}
	result := httptest.NewRecorder()
	p.handler.ServeHTTP(result, request)
	return result
}
func matrixRestore(t *testing.T, p *matrixFileProof, phase string) string {
	t.Helper()
	matrixPhase(t, p, phase)
	if p.miniBot != nil {
		pending, e := p.repo.AdminMFA(t.Context(), p.miniBot.pendingID)
		require.NoError(t, e)
		require.NotNil(t, pending)
		require.False(t, pending.Enabled)
	}
	var count int
	require.NoError(t, p.repo.DB().QueryRow(`SELECT count(*) FROM security_restrictions`).Scan(&count))
	require.Zero(t, count, "actual old dump removed all post-snapshot local security projections")
	var old string
	require.NoError(t, p.primary.QueryRow(`SELECT restore_epoch FROM security_recovery_state WHERE singleton`).Scan(&old))
	require.Equal(t, p.oldEpoch, old, "actual snapshot epoch was restored")
	// No ingress/worker runs between restore completion and trusted bootstrap.
	sales, err := v1candidate.NewSalesStore(p.primary, func() time.Time { return p.now }, nil)
	require.NoError(t, err)
	epoch, err := sales.BeginRestore(context.Background())
	require.NoError(t, err)
	require.NotEqual(t, p.oldEpoch, epoch)
	require.NotEqual(t, p.lastEpoch, epoch)
	p.lastEpoch = epoch
	held, err := p.reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.True(t, held.Hold)
	require.Equal(t, 503, matrixFileRequest(p, "user_token", p.oldUser, "").Code)
	if p.miniBot != nil {
		p.miniBot.held(t)
	}
	return epoch
}
func matrixVerifyFiles(t *testing.T, p *matrixFileProof) {
	if p.miniBot != nil {
		completed := time.Now().UTC().Truncate(time.Second)
		if completed.After(p.now) {
			p.now = completed
		}
	}
	matrixVerifyPreserved(t, p)
	t.Helper()
	// Only this disposable fixture simulates completion after signed-owner replay.
	// Production has no automatic completion/release operation.
	_, err := p.primary.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1 WHERE singleton`, p.now)
	require.NoError(t, err)
	require.Equal(t, 401, matrixFileRequest(p, "user_token", p.oldUser, "").Code)
	require.Equal(t, 401, matrixFileRequest(p, "admin_token", p.oldAdmin, "").Code)
	response := matrixFileRequest(p, "", "", "?download=1&ticket="+p.oldNative)
	require.Equal(t, 403, response.Code, response.Body.String())
	policy, err := p.reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.Error(t, policy.TelegramFresh(p.now.Add(-10*time.Second), p.now), "pre-restore assertion cannot start a new family after restored DB replay")
	fresh, err := policy.IssueUser(matrixKey, p.owner, "", p.now, time.Hour)
	require.NoError(t, err)
	response = matrixFileRequest(p, "user_token", fresh, "")
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Equal(t, matrixBytes, response.Body.Bytes())
	if p.miniBot != nil {
		p.miniBot.verify(t)
	}
}

func matrixVerifyPreserved(t *testing.T, p *matrixFileProof) {
	t.Helper()
	var quota string
	require.NoError(t, p.primary.QueryRow(`SELECT jsonb_build_object('accounts',(SELECT jsonb_agg(to_jsonb(b)) FROM bypass_accounts b),'grants',(SELECT jsonb_agg(to_jsonb(g)) FROM bypass_grants g))::text`).Scan(&quota))
	require.JSONEq(t, p.quotaBefore, quota)
	for id, cipher := range p.mfaCipher {
		m, e := p.repo.AdminMFA(t.Context(), id)
		require.NoError(t, e)
		require.NotNil(t, m)
		require.True(t, m.Enabled)
		require.Equal(t, cipher, m.EncryptedSecret)
		plain, e := p.mfaKeys.Decrypt(strconv.Itoa(id), m.EncryptedSecret)
		require.NoError(t, e)
		require.Equal(t, "JBSWY3DPEHPK3PXP", plain)
	}
}
