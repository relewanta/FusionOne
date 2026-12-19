package r1profile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
)

func supportSent(t *testing.T, f *canonicalAuthFixture, cookie *http.Cookie, text string) supportdto.Message {
	t.Helper()
	r := f.request("POST", "/api/user/support/messages", supportBody(text, uuid.NewString(), ""), cookie)
	require.Equal(t, 200, r.Code, r.Body.String())
	var receipt struct {
		Message supportdto.Message `json:"message"`
	}
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &receipt))
	return receipt.Message
}
func staffQueue(t *testing.T, f *canonicalAuthFixture, cookie *http.Cookie, query string) ([]supportdto.Ticket, *httptest.ResponseRecorder) {
	t.Helper()
	r := f.request("GET", "/api/admin/support/tickets"+query, "", cookie)
	require.Equal(t, 200, r.Code, r.Body.String())
	var rows []supportdto.Ticket
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &rows))
	require.NotNil(t, rows)
	return rows, r
}
func supportTicketBody(ticket string, through int64) string {
	raw, _ := json.Marshal(map[string]any{"ticket_id": ticket, "through_id": through})
	return string(raw)
}
func supportCloseBody(ticket string) string {
	raw, _ := json.Marshal(map[string]string{"ticket_id": ticket})
	return string(raw)
}

func TestCanonicalSupportTeamSQLInboxReadReplyAndIdempotentClose(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	user, _ := f.mini(t, 679111)
	other, _ := f.mini(t, 679112)
	first := supportSent(t, f, user, "Помощь с заказом")
	supportSent(t, f, other, "Другое обращение")
	staff, _ := supportStaffSecurityFixture(t, f, "moderator")
	secondStaff, _ := supportStaffSecurityFixture(t, f, "admin")
	require.Equal(t, 401, f.request("GET", "/api/admin/support/tickets", "", user).Code)
	rows, page := staffQueue(t, f, staff, "?status=open&waiting=true")
	require.Len(t, rows, 2)
	require.Equal(t, "2", page.Header().Get("X-Support-Total"))
	require.Equal(t, "2", page.Header().Get("X-Support-Unread"))
	_, page = staffQueue(t, f, staff, "?q=%D0%9F%D0%BE%D0%BC%D0%BE%D1%89%D1%8C")
	require.Equal(t, "1", page.Header().Get("X-Support-Total"))
	rows, page = staffQueue(t, f, staff, "?summary=true")
	require.Empty(t, rows)
	require.Equal(t, "2", page.Header().Get("X-Support-Open"))
	history := f.request("GET", "/api/admin/support/messages?ticket_id="+first.TicketID, "", staff)
	require.Equal(t, 200, history.Code, history.Body.String())
	_, page = staffQueue(t, f, staff, "")
	require.Equal(t, "2", page.Header().Get("X-Support-Unread"), "fetch is not a read acknowledgment")
	r := f.request("POST", "/api/admin/support/read", supportTicketBody(first.TicketID, 9223372036854775807), staff)
	require.Equal(t, 200, r.Code, r.Body.String())
	_, page = staffQueue(t, f, staff, "")
	require.Equal(t, "1", page.Header().Get("X-Support-Unread"))
	_, page = staffQueue(t, f, secondStaff, "")
	require.Equal(t, "2", page.Header().Get("X-Support-Unread"), "cursors are per staff identity")
	supportSent(t, f, user, "Уточнение")
	require.Equal(t, 200, f.request("POST", "/api/admin/support/read", supportTicketBody(first.TicketID, 1), staff).Code)
	_, page = staffQueue(t, f, staff, "")
	require.Equal(t, "2", page.Header().Get("X-Support-Unread"), "cursor cannot rewind or acknowledge a future message")
	key := uuid.NewString()
	reply := func(text string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/admin/support/reply", strings.NewReader(`{"ticket_id":"`+first.TicketID+`","text":"`+text+`"}`))
		req.Host = "my.example.test"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		req.AddCookie(staff)
		w := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(w, req)
		return w
	}
	r = reply("Ответ сотрудника")
	require.Equal(t, 200, r.Code, r.Body.String())
	firstReceipt := r.Body.String()
	r = reply("Ответ сотрудника")
	require.Equal(t, 200, r.Code, r.Body.String())
	require.Equal(t, firstReceipt, r.Body.String())
	require.Equal(t, 409, reply("Другой ответ").Code)
	rows, _ = staffQueue(t, f, staff, "?waiting=true")
	require.Len(t, rows, 1)
	body := supportCloseBody(first.TicketID)
	for range 2 {
		r = f.request("POST", "/api/admin/support/close", body, staff)
		require.Equal(t, 200, r.Code, r.Body.String())
	}
	rows, page = staffQueue(t, f, staff, "?status=closed")
	require.Len(t, rows, 1)
	require.Equal(t, first.TicketID, rows[0].ID)
	require.Equal(t, "1", page.Header().Get("X-Support-Open"))
	var auditCount int
	var diff string
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*),min(safe_diff::text) FROM admin_audit WHERE action='support_closed' AND safe_diff->>'ticket_id'=$1`, first.TicketID).Scan(&auditCount, &diff))
	require.Equal(t, 1, auditCount)
	require.NotContains(t, diff, "Помощь")
	require.NotContains(t, diff, "Ответ")
	require.Equal(t, 200, reply("Ответ сотрудника").Code, "exact committed replay survives close")
	require.Equal(t, 503, f.request("POST", "/api/admin/support/reply", supportBody("late", uuid.NewString(), first.TicketID), staff).Code)
	next := supportSent(t, f, user, "Новое обращение")
	require.NotEqual(t, first.TicketID, next.TicketID)
	require.Equal(t, 200, f.request("GET", "/api/user/support/messages?ticket_id="+first.TicketID, "", user).Code)
}

func TestCanonicalSupportTeamSQLCloseSerializesReplyAndAuditsOnce(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	user, _ := f.mini(t, 679113)
	m := supportSent(t, f, user, "help")
	closer, _ := supportStaffSecurityFixture(t, f, "moderator")
	replier, _ := supportStaffSecurityFixture(t, f, "moderator")
	start := make(chan struct{})
	closeCodes := make(chan int, 4)
	replyCode := make(chan int, 1)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			closeCodes <- f.request("POST", "/api/admin/support/close", supportCloseBody(m.TicketID), closer).Code
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		replyCode <- f.request("POST", "/api/admin/support/reply", supportBody("racing reply", uuid.NewString(), m.TicketID), replier).Code
	}()
	close(start)
	wg.Wait()
	close(closeCodes)
	for code := range closeCodes {
		require.Equal(t, 200, code)
	}
	code := <-replyCode
	require.Contains(t, []int{200, 503}, code)
	var revision, count, audits int64
	var state string
	require.NoError(t, f.f.DB.QueryRow(`SELECT revision,state,(SELECT count(*) FROM support_messages WHERE ticket_id=$1),(SELECT count(*) FROM admin_audit WHERE action='support_closed' AND safe_diff->>'ticket_id'=$1::text) FROM support_tickets WHERE id=$1`, m.TicketID).Scan(&revision, &state, &count, &audits))
	expected := int64(1)
	if code == 200 {
		expected++
	}
	require.Equal(t, expected, count)
	require.Equal(t, expected+2, revision)
	require.Equal(t, int64(1), audits)
	require.Equal(t, "closed", state)
	require.Equal(t, 503, f.request("POST", "/api/admin/support/reply", supportBody("after close", uuid.NewString(), m.TicketID), replier).Code)
}

func TestCanonicalSupportTeamSQLAuditRollbackAndStaleSessionDenial(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	user, _ := f.mini(t, 679114)
	m := supportSent(t, f, user, "help")
	staff, id := supportStaffSecurityFixture(t, f, "moderator")
	_, err := f.f.DB.Exec(`CREATE FUNCTION fail_support_close() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='support_closed' THEN RAISE EXCEPTION 'synthetic audit failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_support_close BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_support_close()`)
	require.NoError(t, err)
	require.Equal(t, 503, f.request("POST", "/api/admin/support/close", supportCloseBody(m.TicketID), staff).Code)
	var state string
	var revision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT state,revision FROM support_tickets WHERE id=$1`, m.TicketID).Scan(&state, &revision))
	require.Equal(t, "open", state)
	require.Equal(t, int64(2), revision)
	_, err = f.f.DB.Exec(`DROP TRIGGER fail_support_close ON admin_audit;DROP FUNCTION fail_support_close()`)
	require.NoError(t, err)
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	p := actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(id), Role: "moderator"}.WithStaffSession(repository.SessionTokenDigest(staff.Value), f.now, f.now.Add(time.Hour))
	ctx := context.WithValue(actor.WithContext(t.Context(), p), supportSessionKey{}, supportSession{epoch: epoch})
	store, err := v1candidate.NewSupportStore(t.Context(), f.f.DB, canonicalSupportAuthority{f.auth.Now}, f.auth.Now)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO revoked_sessions(token_hash,expires_at) VALUES($1,$2)`, repository.SessionTokenDigest(staff.Value), f.now.Add(time.Hour))
	require.NoError(t, err)
	_, err = store.Queue(ctx, supportdto.QueueQuery{})
	require.ErrorIs(t, err, actor.ErrForbidden)
	require.ErrorIs(t, store.ReadTicket(ctx, m.TicketID, m.ID), actor.ErrForbidden)
	require.ErrorIs(t, store.CloseTicket(ctx, m.TicketID), actor.ErrForbidden)
	require.Equal(t, 401, f.request("GET", "/api/admin/support/tickets", "", staff).Code)
	fresh, _ := supportStaffSecurityFixture(t, f, "moderator")
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true,revision=revision+1`)
	require.NoError(t, err)
	require.Equal(t, 503, f.request("POST", "/api/admin/support/close", supportCloseBody(m.TicketID), fresh).Code)
}

func TestCanonicalSupportTeamSQLPaginationAndInputBounds(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	user, _ := f.mini(t, 679115)
	m := supportSent(t, f, user, "help")
	staff, _ := supportStaffSecurityFixture(t, f, "moderator")
	_, err := f.f.DB.Exec(`INSERT INTO support_tickets(id,user_id,revision,state,created_at,updated_at) SELECT gen_random_uuid(),$1,1,'closed',$2,$2 FROM generate_series(1,101)`, m.SenderID, f.now)
	require.NoError(t, err)
	first, r := staffQueue(t, f, staff, "?status=closed")
	require.Len(t, first, 100)
	require.Equal(t, "101", r.Header().Get("X-Support-Total"))
	last, _ := staffQueue(t, f, staff, "?status=closed&offset=100")
	require.Len(t, last, 1)
	for _, row := range first {
		require.NotEqual(t, last[0].ID, row.ID)
	}
	empty, r := staffQueue(t, f, staff, "?status=closed&offset=101")
	require.Empty(t, empty)
	require.Equal(t, "101", r.Header().Get("X-Support-Total"))
	for _, q := range []string{"?status=other", "?offset=-1", "?offset=1000001", "?offset=NaN", "?q=%00"} {
		require.Equal(t, 400, f.request("GET", "/api/admin/support/tickets"+q, "", staff).Code)
	}
	for _, body := range []string{`{}`, `{"ticket_id":"bad","through_id":1}`, `{"ticket_id":"` + m.TicketID + `","through_id":0}`, `{"ticket_id":"` + m.TicketID + `","through_id":9223372036854775808}`} {
		require.Equal(t, 400, f.request("POST", "/api/admin/support/read", body, staff).Code)
	}
	require.Equal(t, 403, f.request("POST", "/api/admin/support/close", supportCloseBody(uuid.NewString()), staff).Code)
	require.Equal(t, 400, f.request("POST", "/api/admin/support/close", `{"ticket_id":"`+m.TicketID+`","extra":true}`, staff).Code)
}

func TestCanonicalSupportClaimSQLConcurrentOwnersAndReleaseRules(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	user, _ := f.mini(t, 679121)
	m := supportSent(t, f, user, "help")
	left, leftID := supportStaffSecurityFixture(t, f, "moderator")
	right, rightID := supportStaffSecurityFixture(t, f, "moderator")
	owner, _ := supportStaffSecurityFixture(t, f, "admin")
	body := supportCloseBody(m.TicketID)
	start := make(chan struct{})
	results := make(chan struct {
		id   int
		code int
	}, 2)
	var wg sync.WaitGroup
	for _, staff := range []struct {
		id     int
		cookie *http.Cookie
	}{{leftID, left}, {rightID, right}} {
		wg.Add(1)
		go func(id int, cookie *http.Cookie) {
			defer wg.Done()
			<-start
			results <- struct {
				id   int
				code int
			}{id, f.request("POST", "/api/admin/support/claim", body, cookie).Code}
		}(staff.id, staff.cookie)
	}
	close(start)
	wg.Wait()
	close(results)
	winner := 0
	for result := range results {
		if result.code == 200 {
			require.Zero(t, winner)
			winner = result.id
		} else {
			require.Equal(t, 409, result.code)
		}
	}
	require.NotZero(t, winner)
	winning, losing := left, right
	if winner == rightID {
		winning, losing = right, left
	}
	rows, _ := staffQueue(t, f, winning, "")
	require.Len(t, rows, 1)
	require.Equal(t, winner, rows[0].AssignedAdminID)
	require.Equal(t, 200, f.request("POST", "/api/admin/support/claim", body, winning).Code, "same assignee retry is idempotent")
	var audits int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='support_assignment'`).Scan(&audits))
	require.Equal(t, 1, audits)
	release := `{"ticket_id":"` + m.TicketID + `","release":true}`
	require.Equal(t, 409, f.request("POST", "/api/admin/support/claim", release, losing).Code)
	require.Equal(t, 200, f.request("POST", "/api/admin/support/claim", release, owner).Code)
	require.Equal(t, 200, f.request("POST", "/api/admin/support/claim", body, losing).Code)
	require.Equal(t, 200, f.request("POST", "/api/admin/support/reply", supportBody("assignment is not an ACL", uuid.NewString(), m.TicketID), winning).Code)
	require.Equal(t, 200, f.request("POST", "/api/admin/support/claim", release, losing).Code)
	require.Equal(t, 409, f.request("POST", "/api/admin/support/claim", release, losing).Code, "unassigned release preserves existing moderator rules")
	require.Equal(t, 200, f.request("POST", "/api/admin/support/close", body, owner).Code)
	require.Equal(t, 409, f.request("POST", "/api/admin/support/claim", body, winning).Code)
}

func TestCanonicalSupportClaimSQLAuditRollbackAndCurrentMembership(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	user, _ := f.mini(t, 679122)
	m := supportSent(t, f, user, "help")
	staff, id := supportStaffSecurityFixture(t, f, "moderator")
	require.Equal(t, 401, f.request("POST", "/api/admin/support/claim", supportCloseBody(m.TicketID), user).Code)
	require.Equal(t, 400, f.request("POST", "/api/admin/support/claim", `{"ticket_id":"`+m.TicketID+`","admin_id":999}`, staff).Code)
	_, err := f.f.DB.Exec(`CREATE FUNCTION fail_support_claim() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action IN ('support_assignment','support_closed') THEN RETURN NULL; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_support_claim BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_support_claim()`)
	require.NoError(t, err)
	require.Equal(t, 503, f.request("POST", "/api/admin/support/claim", supportCloseBody(m.TicketID), staff).Code)
	require.Equal(t, 503, f.request("POST", "/api/admin/support/close", supportCloseBody(m.TicketID), staff).Code)
	rows, _ := staffQueue(t, f, staff, "")
	require.Zero(t, rows[0].AssignedAdminID)
	_, err = f.f.DB.Exec(`DROP TRIGGER fail_support_claim ON admin_audit;DROP FUNCTION fail_support_claim()`)
	require.NoError(t, err)
	require.Equal(t, 200, f.request("POST", "/api/admin/support/claim", supportCloseBody(m.TicketID), staff).Code)
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	p := actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(id), Role: "moderator"}.WithStaffSession(repository.SessionTokenDigest(staff.Value), f.now, f.now.Add(time.Hour))
	ctx := context.WithValue(actor.WithContext(t.Context(), p), supportSessionKey{}, supportSession{epoch: epoch})
	store, err := v1candidate.NewSupportStore(t.Context(), f.f.DB, canonicalSupportAuthority{f.auth.Now}, f.auth.Now)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='disabled' WHERE id=$1`, id)
	require.NoError(t, err)
	require.ErrorIs(t, store.ClaimTicket(ctx, m.TicketID, true), actor.ErrForbidden)
	require.Equal(t, 401, f.request("POST", "/api/admin/support/claim", supportCloseBody(m.TicketID), staff).Code)
	_, err = f.f.DB.Exec(`DELETE FROM admin_users WHERE id=$1`, id)
	require.NoError(t, err)
	var assigned int
	require.NoError(t, f.f.DB.QueryRow(`SELECT COALESCE(assigned_admin_id,0) FROM support_tickets WHERE id=$1`, m.TicketID).Scan(&assigned))
	require.Zero(t, assigned)
}
