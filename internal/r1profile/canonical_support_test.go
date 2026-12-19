package r1profile

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	supportdto "remnawave-fusion/internal/contracts/support"
)

func supportBody(text, key, ticket string) string {
	raw, _ := json.Marshal(map[string]string{"text": text, "request_id": key, "ticket_id": ticket})
	return string(raw)
}
func TestCanonicalSupportSQLBeforeReadinessReplayOwnershipLimitsAndHold(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 6789321)
	require.Equal(t, 503, f.request("POST", "/api/user/orders/quote", `{}`, cookie).Code)
	require.Equal(t, 401, f.request("GET", "/api/user/support/messages", "").Code)
	key := uuid.NewString()
	body := supportBody("Нужна помощь с оплатой", key, "")
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- f.request("POST", "/api/user/support/messages", body, cookie).Code }()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		require.Equal(t, 200, code)
	}
	var owner, ticket string
	var messages, tickets, requests int
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=6789321`).Scan(&owner))
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*),min(ticket_id::text) FROM support_messages WHERE user_id=$1`, owner).Scan(&messages, &ticket))
	require.Equal(t, 1, messages)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM support_tickets WHERE user_id=$1`, owner).Scan(&tickets))
	require.Equal(t, 1, tickets)
	require.NoError(t, f.f.DB.QueryRow(`SELECT sum(requests) FROM support_ingress_usage WHERE actor_key=$1`, "user:"+owner).Scan(&requests))
	require.Equal(t, 1, requests)
	var legal int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM legal_acceptances WHERE user_id=$1`, owner).Scan(&legal))
	require.Zero(t, legal)
	require.Equal(t, 409, f.request("POST", "/api/user/support/messages", supportBody("changed", key, ""), cookie).Code)
	other, _ := f.mini(t, 6789322)
	require.Equal(t, 403, f.request("GET", "/api/user/support/messages?ticket_id="+ticket, "", other).Code)
	require.Equal(t, 400, f.request("POST", "/api/user/support/messages", supportBody(strings.Repeat("я", 4097), uuid.NewString(), ""), cookie).Code)
	require.Equal(t, 200, f.request("POST", "/api/user/support/messages", supportBody(strings.Repeat("я", 4096), uuid.NewString(), ""), cookie).Code)
	require.Equal(t, 400, f.request("POST", "/api/user/support/messages", `{"text":"x","text":"y","request_id":"`+uuid.NewString()+`"}`, cookie).Code)
	for range 13 {
		require.Equal(t, 200, f.request("POST", "/api/user/support/messages", supportBody("more", uuid.NewString(), ""), cookie).Code)
	}
	require.Equal(t, 429, f.request("POST", "/api/user/support/messages", supportBody("overflow", uuid.NewString(), ""), cookie).Code)
	require.Equal(t, 200, f.request("POST", "/api/user/support/messages", body, cookie).Code, "replay does not consume more quota")
	history := f.request("GET", "/api/user/support/messages", "", cookie)
	require.Equal(t, 200, history.Code)
	var list []supportdto.Message
	require.NoError(t, json.Unmarshal(history.Body.Bytes(), &list))
	require.Len(t, list, 15)
	require.Equal(t, "Нужна помощь с оплатой", list[0].Text)
	require.Contains(t, history.Header().Get("Cache-Control"), "no-store")
	require.Equal(t, 400, f.request("GET", "/api/user/support/messages?before_id=-1", "", cookie).Code)
	page := f.request("GET", "/api/user/support/messages?before_id="+strconv.FormatInt(list[1].ID, 10), "", cookie)
	require.Equal(t, 200, page.Code)
	require.NoError(t, json.Unmarshal(page.Body.Bytes(), &list))
	require.Len(t, list, 1)
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	require.Equal(t, 503, f.request("POST", "/api/user/support/messages", body, cookie).Code)
	require.Equal(t, 503, f.request("GET", "/api/user/support/messages", "", cookie).Code)
}
func TestCanonicalSupportSQLModeratorReplyClosedTicketAndDemotion(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 6789331)
	result := f.request("POST", "/api/user/support/messages", supportBody("help", uuid.NewString(), ""), cookie)
	require.Equal(t, 200, result.Code, result.Body.String())
	var sent struct {
		Message supportdto.Message `json:"message"`
	}
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &sent))
	staff, staffID := supportStaffSecurityFixture(t, f, "moderator")
	require.Equal(t, 401, f.request("GET", "/api/admin/support/messages?ticket_id="+sent.Message.TicketID, "").Code)
	reply := supportBody("Отвечаем", uuid.NewString(), sent.Message.TicketID)
	w := f.request("POST", "/api/admin/support/messages", reply, staff)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 200, f.request("POST", "/api/admin/support/messages", reply, staff).Code)
	w = f.request("GET", "/api/user/support/messages", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"sender_type":"admin"`)
	stateResult := f.request("GET", "/api/user/support/state", "", cookie)
	require.Equal(t, 200, stateResult.Code)
	var state supportdto.State
	require.NoError(t, json.Unmarshal(stateResult.Body.Bytes(), &state))
	require.Equal(t, int64(1), state.UnreadCount)
	require.Equal(t, 200, f.request("POST", "/api/user/support/read", `{"through_id":9223372036854775807}`, cookie).Code)
	require.Equal(t, 200, f.request("POST", "/api/user/support/read", `{"through_id":1}`, cookie).Code)
	stateResult = f.request("GET", "/api/user/support/state", "", cookie)
	require.Equal(t, 200, stateResult.Code)
	require.NoError(t, json.Unmarshal(stateResult.Body.Bytes(), &state))
	require.Zero(t, state.UnreadCount)
	require.Equal(t, 200, f.request("POST", "/api/admin/support/messages", supportBody("new after read", uuid.NewString(), sent.Message.TicketID), staff).Code)
	stateResult = f.request("GET", "/api/user/support/state", "", cookie)
	require.Equal(t, 200, stateResult.Code)
	require.NoError(t, json.Unmarshal(stateResult.Body.Bytes(), &state))
	require.Equal(t, int64(1), state.UnreadCount)

	_, err := f.f.DB.Exec(`UPDATE support_tickets SET state='closed',revision=revision+1 WHERE id=$1`, sent.Message.TicketID)
	require.NoError(t, err)
	require.Equal(t, 503, f.request("POST", "/api/admin/support/messages", supportBody("late", uuid.NewString(), sent.Message.TicketID), staff).Code)
	// Original request retry is still the same committed reply, even after close.
	require.Equal(t, 200, f.request("POST", "/api/admin/support/messages", reply, staff).Code)
	_, err = f.f.DB.Exec(`DELETE FROM admin_users WHERE id=$1`, staffID)
	require.NoError(t, err)
	require.Equal(t, 401, f.request("GET", "/api/admin/support/messages?ticket_id="+sent.Message.TicketID, "", staff).Code)
	// The user can start another open ticket; old closed history is retained.
	require.Equal(t, 200, f.request("POST", "/api/user/support/messages", supportBody("follow up", uuid.NewString(), ""), cookie).Code)
}
func TestCanonicalSupportSQLCurrentSessionRevocationFencesReplay(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 6789341)
	body := supportBody("help", uuid.NewString(), "")
	require.Equal(t, 200, f.request("POST", "/api/user/support/messages", body, cookie).Code)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=6789341`).Scan(&owner))
	_, err := f.f.DB.Exec(`INSERT INTO session_barriers(kind,subject,not_before) VALUES('user',$1,$2)`, owner, f.now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, 401, f.request("POST", "/api/user/support/messages", body, cookie).Code)
	var epoch string
	var revision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state WHERE singleton`).Scan(&epoch))
	require.NoError(t, f.f.DB.QueryRow(`SELECT revision FROM users WHERE id=$1`, owner).Scan(&revision))
	proof := supportSession{owner: owner, hash: repository.SessionTokenDigest(cookie.Value), epoch: epoch, revision: revision, issued: f.now, expires: f.now.Add(time.Hour)}
	ctx := context.WithValue(actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner}), supportSessionKey{}, proof)
	store, err := v1candidate.NewSupportStore(t.Context(), f.f.DB, canonicalSupportAuthority{func() time.Time { return f.now }}, func() time.Time { return f.now })
	require.NoError(t, err)
	_, err = store.Send(ctx, supportdto.Command{RequestID: uuid.NewString(), Text: "stale proof"})
	require.ErrorIs(t, err, actor.ErrForbidden)

}

func TestCanonicalSupportSQLPreservesHTTPIPBudgetAcrossReplays(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 6789351)
	body := supportBody("help", uuid.NewString(), "")
	remote := "same-support-ip-" + uuid.NewString() + ":1234"
	for n := 0; n < 16; n++ {
		r := httptest.NewRequest("POST", "/api/user/support/messages", strings.NewReader(body))
		r.Host = "my.example.test"
		r.RemoteAddr = remote
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(w, r)
		want := 200
		if n == 15 {
			want = 429
		}
		require.Equal(t, want, w.Code, w.Body.String())
	}
}
