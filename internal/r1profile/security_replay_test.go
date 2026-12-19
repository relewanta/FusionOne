package r1profile

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOfflineRestrictionSQLReplaySignedOwnerAllKindsAndDenyConsumers(t *testing.T) {
	runOfflineRestrictionSQL(t, false)
}
func TestOfflineRestrictionSQLDumpRestoreMatrix(t *testing.T) { runOfflineRestrictionSQL(t, true) }
func TestOfflinePendingMFAMiniBotDumpRestore(t *testing.T)    { runOfflineRestrictionSQL(t, true, true) }
func runOfflineRestrictionSQL(t *testing.T, dumpRestore bool, extended ...bool) {
	f := testutil.R1PaidDevices(t, v1candidate.InstallFresh)
	repo := repository.New(testutil.Postgres(t))
	now := time.Now().UTC().Truncate(time.Second)
	epoch := uuid.NewString()
	_, err := f.DB.Exec(`INSERT INTO security_recovery_state(singleton,restore_epoch,recovery_hold,restore_completed_at,revision) VALUES(true,$1,true,NULL,1)`, epoch)
	require.NoError(t, err)
	skew := time.Second
	reader, err := v1candidate.NewRestoreSessionReader(f.DB, &skew)
	require.NoError(t, err)
	sink, err := NewOfflineSecuritySink(reader, repo)
	require.NoError(t, err)
	passwordHash, e := bcrypt.GenerateFromPassword([]byte("synthetic-restored-password"), bcrypt.MinCost)
	require.NoError(t, e)
	keys, err := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))})
	require.NoError(t, err)
	admins := map[string]*repository.AdminUser{}
	ciphers := map[int]string{}
	for _, name := range []string{"remove", "downgrade", "password", "healthy"} {
		a := &repository.AdminUser{Login: name, PasswordHash: string(passwordHash), Role: "admin", Name: "Synthetic"}
		require.NoError(t, repo.AdminUser.Create(t.Context(), a))
		a, err = repo.AdminUser.GetByID(t.Context(), a.ID)
		require.NoError(t, err)
		admins[name] = a
		cipher, e := keys.Encrypt(strconv.Itoa(a.ID), "JBSWY3DPEHPK3PXP")
		require.NoError(t, e)
		ciphers[a.ID] = cipher
		_, err = repo.DB().Exec(`INSERT INTO admin_mfa(admin_id,secret,enabled) VALUES($1,$2,true)`, a.ID, cipher)
		require.NoError(t, err)
	}
	for _, id := range []string{f.Owner, f.OtherOwner} {
		_, err = repo.DB().Exec(`INSERT INTO users(id,email,is_active) VALUES($1,$2,true)`, id, id+"@example.test")
		require.NoError(t, err)
	}
	retired, healthy := uuid.NewString(), uuid.NewString()
	_, err = f.DB.Exec(`INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$3,'ordinary',1,'fixture/retired','current'),($2,$4,'bypass',3,'fixture/healthy','current')`, retired, healthy, f.Owner, f.OtherOwner)
	require.NoError(t, err)
	var proof *matrixFileProof
	if dumpRestore {
		proof = matrixSnapshot(t, f.DB, repo, reader, now, epoch, f.OtherOwner, admins["password"].ID, len(extended) > 0 && extended[0])
	}
	var beforeMoney, beforePeriods string
	require.NoError(t, f.DB.QueryRow(`SELECT jsonb_agg(to_jsonb(f))::text FROM financial_events f`).Scan(&beforeMoney))
	require.NoError(t, f.DB.QueryRow(`SELECT jsonb_agg(to_jsonb(p))::text FROM access_periods p`).Scan(&beforePeriods))
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	sealer, err := recovery.NewSealer(&key.PublicKey, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	var inventory []recovery.SecurityObject
	var envelopes []recovery.Envelope
	events := []recovery.SecurityIntent{
		{Kind: "logout", SubjectKind: "user", SubjectID: f.Owner, SessionHash: repository.SessionTokenDigest("fixture token")},
		{Kind: "revoke_all", SubjectKind: "admin", SubjectID: repository.AdminSecuritySubject(admins["healthy"])},
		{Kind: "role_remove", SubjectKind: "admin", SubjectID: repository.AdminSecuritySubject(admins["remove"])},
		{Kind: "role_downgrade", SubjectKind: "admin", SubjectID: repository.AdminSecuritySubject(admins["downgrade"])},
		{Kind: "ban", SubjectKind: "user", SubjectID: f.Owner},
		{Kind: "password_change", SubjectKind: "admin", SubjectID: repository.AdminSecuritySubject(admins["password"])},
		{Kind: "auth_revision", SubjectKind: "user", SubjectID: f.Owner},
		{Kind: "vpn_retire", SubjectKind: "remote_identity", SubjectID: retired, RetiredEpoch: 1},
	}
	for i := range events {
		e := &events[i]
		e.Version = 1
		e.OperationID = uuid.NewString()
		e.Revision = int64(i + 1)
		e.Actor = "synthetic-verified-owner"
		e.Reason = "synthetic-snapshot-restriction"
		e.CreatedAt = now
		raw, err := json.Marshal(e)
		require.NoError(t, err)
		envelope, err := sealer.Seal(recovery.Binding{OrderID: e.OperationID, Stage: "security_intent"}, raw)
		require.NoError(t, err)
		inventory = append(inventory, recovery.SecurityObject{OperationID: e.OperationID, CipherHash: envelope.CipherHash()})
		envelopes = append(envelopes, envelope)
	}
	hash, err := recovery.SecurityInventoryHash(inventory)
	require.NoError(t, err)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	review := recovery.SecurityOwnerReview{Version: 1, Epoch: epoch, InventoryHash: hash, CustodyRef: "synthetic-offline-owner", ReviewedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}
	message, err := review.SigningBytes()
	require.NoError(t, err)
	raw, err := json.Marshal(review)
	require.NoError(t, err)
	owner, err := recovery.NewOfflineSecurityOwner(public, raw, ed25519.Sign(private, message), func() time.Time { return now })
	require.NoError(t, err)
	badSignature := ed25519.Sign(private, message)
	badSignature[0] ^= 1
	_, err = recovery.NewOfflineSecurityOwner(public, raw, badSignature, func() time.Time { return now })
	require.ErrorIs(t, err, recovery.ErrPolicyRequired)
	wrongPublic, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	_, err = recovery.NewOfflineSecurityOwner(wrongPublic, raw, ed25519.Sign(private, message), func() time.Time { return now })
	require.ErrorIs(t, err, recovery.ErrPolicyRequired)
	expired, err := recovery.NewOfflineSecurityOwner(public, raw, ed25519.Sign(private, message), func() time.Time { return review.ExpiresAt })
	require.NoError(t, err)
	require.ErrorIs(t, expired.VerifyCompleteSecurityInventory(t.Context(), epoch, hash), recovery.ErrPolicyRequired)
	early, err := recovery.NewOfflineSecurityOwner(public, raw, ed25519.Sign(private, message), func() time.Time { return review.ReviewedAt.Add(-time.Nanosecond) })
	require.NoError(t, err)
	require.ErrorIs(t, early.VerifyCompleteSecurityInventory(t.Context(), epoch, hash), recovery.ErrPolicyRequired)
	require.ErrorIs(t, owner.VerifyCompleteSecurityInventory(t.Context(), epoch, "wrong inventory"), recovery.ErrPolicyRequired)
	require.NoError(t, recovery.ReplaySecurity(t.Context(), epoch, inventory, envelopes, key, owner, sink))
	require.NoError(t, recovery.ReplaySecurity(t.Context(), epoch, inventory, envelopes, key, owner, sink))
	if dumpRestore {
		for _, phase := range []string{"restore", "restore_again"} {
			epoch = matrixRestore(t, proof, phase)
			// The previous owner review is tied to the former epoch and must fail.
			require.Error(t, recovery.ReplaySecurity(t.Context(), epoch, inventory, envelopes, key, owner, sink))
			review.Epoch = epoch
			message, err = review.SigningBytes()
			require.NoError(t, err)
			raw, err = json.Marshal(review)
			require.NoError(t, err)
			owner, err = recovery.NewOfflineSecurityOwner(public, raw, ed25519.Sign(private, message), func() time.Time { return now })
			require.NoError(t, err)
			require.NoError(t, recovery.ReplaySecurity(t.Context(), epoch, inventory, envelopes, key, owner, sink))
			matrixVerifyFiles(t, proof)
		}
	}
	if proof != nil && proof.miniBot != nil {
		now = proof.now
	}
	var count int
	require.NoError(t, repo.DB().QueryRow(`SELECT count(*) FROM security_restrictions`).Scan(&count))
	require.Equal(t, 8, count)
	for _, name := range []string{"remove", "password"} {
		denied, err := repo.AdminSecurityDenied(t.Context(), admins[name].ID)
		require.NoError(t, err)
		require.True(t, denied)
	}
	downgraded, err := repo.AdminUser.GetByID(t.Context(), admins["downgrade"].ID)
	require.NoError(t, err)
	require.Equal(t, "moderator", downgraded.Role)
	denied, err := repo.AdminSecurityDenied(t.Context(), admins["healthy"].ID)
	require.NoError(t, err)
	require.False(t, denied)
	denied, err = repo.SecurityDenied(t.Context(), "user", f.Owner)
	require.NoError(t, err)
	require.True(t, denied)
	var projectionState string
	require.NoError(t, f.DB.QueryRow(`SELECT access_state FROM users WHERE id=$1`, f.Owner).Scan(&projectionState))
	require.Equal(t, "banned", projectionState)
	require.NoError(t, f.DB.QueryRow(`SELECT state FROM remote_identities WHERE id=$1`, retired).Scan(&projectionState))
	require.Equal(t, "retired", projectionState)
	require.NoError(t, f.DB.QueryRow(`SELECT state FROM remote_identities WHERE id=$1`, healthy).Scan(&projectionState))
	require.Equal(t, "current", projectionState)
	// Even fresh, correctly signed cookies cannot bypass concrete deny projection.
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1 WHERE singleton`, func() time.Time {
		if dumpRestore {
			return now
		}
		return now.Add(-time.Minute)
	}())
	require.NoError(t, err) // fixture-only completion, no release API
	p, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	signing := "synthetic-replay-same-session-signing-key"
	token, err := p.IssueAdmin(signing, admins["password"].ID, "password", "admin", now, time.Hour)
	require.NoError(t, err)
	reached := false
	handler := middleware.SecurityRestrictions(repo, signing, signing)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	request := httptest.NewRequest("GET", "/api/files/private", nil)
	request.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, 403, response.Code)
	require.False(t, reached)
	var after string
	require.NoError(t, f.DB.QueryRow(`SELECT jsonb_agg(to_jsonb(f))::text FROM financial_events f`).Scan(&after))
	require.JSONEq(t, beforeMoney, after)
	require.NoError(t, f.DB.QueryRow(`SELECT jsonb_agg(to_jsonb(p))::text FROM access_periods p`).Scan(&after))
	require.JSONEq(t, beforePeriods, after)
	for _, a := range admins {
		m, err := repo.AdminMFA(t.Context(), a.ID)
		require.NoError(t, err)
		if !dumpRestore {
			require.Equal(t, ciphers[a.ID], m.EncryptedSecret)
			require.True(t, m.Enabled)
		}
	}
	// Attestation from this epoch must never approve a second disaster restore.
	require.Error(t, recovery.ReplaySecurity(context.Background(), uuid.NewString(), inventory, envelopes, key, owner, sink))
	current, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	require.True(t, current.Hold)
	require.Equal(t, epoch, current.Epoch)
	// Reuse/change of an integer admin ID cannot silently adopt the old mapping.
	_, err = repo.DB().Exec(`UPDATE admin_users SET login='changed-identity' WHERE id=$1`, admins["password"].ID)
	require.NoError(t, err)
	_, err = repo.ResolveAdminSecuritySubject(t.Context(), repository.AdminSecuritySubject(admins["password"]))
	require.Error(t, err)
	changed := events[0]
	changed.Revision++
	require.ErrorIs(t, repo.ReplaySecurityRestriction(t.Context(), epoch, changed), recovery.ErrConflict)
	// Exercise actual NEW password authentication with the old restored hash.
	redisAddr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, redisAddr)
	sm := state.New(redisAddr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	cfg := &config.Config{JWTAdminSecret: signing, JWTUserSecret: signing, MFAKeys: keys}
	adminHandler := admin.NewHandler(cfg, repo, nil, nil, sm, nil)
	adminHandler, err = adminHandler.WithR1RestoreSessions(reader, func() time.Time { return now })
	require.NoError(t, err)
	// The preceding wrong-epoch rejection intentionally held recovery again.
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1 WHERE singleton`, now)
	require.NoError(t, err)
	for _, login := range []string{"remove", "healthy"} {
		code, e := auth.TOTP("JBSWY3DPEHPK3PXP", time.Now().Unix()/30)
		require.NoError(t, e)
		req := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(`{"login":"`+login+`","password":"synthetic-restored-password","code":"`+code+`"}`))
		remoteID := uuid.New()
		req.RemoteAddr = net.JoinHostPort(net.IP(remoteID[:4]).String(), "12345")
		rec := httptest.NewRecorder()
		adminHandler.HandleWebAdminLogin(rec, req)
		if login == "healthy" {
			require.Equal(t, 200, rec.Code, rec.Body.String())
			require.NotEmpty(t, rec.Result().Cookies())
		} else {
			require.Equal(t, 503, rec.Code, rec.Body.String())
			require.Empty(t, rec.Result().Cookies())
		}
	}

}
