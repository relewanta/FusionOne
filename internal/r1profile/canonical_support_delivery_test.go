package r1profile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	supportdto "remnawave-fusion/internal/contracts/support"
)

type supportReplyEmailCapture struct {
	to, subject, body string
	err               error
	sends             int
}

func (f *supportReplyEmailCapture) SendEmailContext(_ context.Context, to, subject, body string) error {
	f.to, f.subject, f.body = to, subject, body
	f.sends++
	return f.err
}

func TestCanonicalSupportReplyDeliveryUsesBoundEmailAndRetries(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	userCookie, _ := f.mini(t, 6789341)
	userID, err := uuid.Parse(func() string {
		var id string
		require.NoError(t, f.f.DB.QueryRow(`SELECT id::text FROM users WHERE telegram_id=6789341`).Scan(&id))
		return id
	}())
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE users SET verified_email='qa-support@example.test' WHERE id=$1`, userID)
	require.NoError(t, err)
	created := f.request(http.MethodPost, "/api/user/support/messages", supportBody("Need assistance", uuid.NewString(), ""), userCookie)
	require.Equal(t, 200, created.Code, created.Body.String())
	var sent struct {
		Message supportdto.Message `json:"message"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &sent))
	staff, _ := supportStaffSecurityFixture(t, f, "moderator")
	reply := f.request(http.MethodPost, "/api/admin/support/reply", supportBody("Answer <safe>", uuid.NewString(), sent.Message.TicketID), staff)
	require.Equal(t, 200, reply.Code, reply.Body.String())
	var pending int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM support_notification_outbox WHERE user_id=$1 AND state='pending'`, userID).Scan(&pending))
	require.Equal(t, 1, pending)
	now := time.Now().UTC()
	sender := &supportReplyEmailCapture{}
	worker := &canonicalSupportReplyDelivery{db: f.f.DB, smtp: sender, userDomain: "https://account.example.test", now: func() time.Time { return now }}
	require.NoError(t, worker.Tick(t.Context()))
	require.Equal(t, 1, sender.sends)
	require.Equal(t, "qa-support@example.test", sender.to)
	require.Contains(t, sender.body, "Answer &lt;safe&gt;")
	require.Contains(t, sender.body, "https://account.example.test/dashboard?chat=1&amp;section=help")
	var delivered int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM support_notification_outbox WHERE user_id=$1 AND state='delivered' AND delivered_at IS NOT NULL`, userID).Scan(&delivered))
	require.Equal(t, 1, delivered)
	require.NoError(t, worker.Tick(t.Context()))
	require.Equal(t, 1, sender.sends, "a delivered reply is not resent")
}

func TestCanonicalSupportReplyDeliveryHonorsOptOutAndKeepsFailedSendPending(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	userCookie, _ := f.mini(t, 6789342)
	var userID uuid.UUID
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=6789342`).Scan(&userID))
	_, err := f.f.DB.Exec(`UPDATE users SET verified_email='qa-support@example.test' WHERE id=$1`, userID)
	require.NoError(t, err)
	created := f.request(http.MethodPost, "/api/user/support/messages", supportBody("Need assistance", uuid.NewString(), ""), userCookie)
	require.Equal(t, 200, created.Code)
	var sent struct {
		Message supportdto.Message `json:"message"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &sent))
	staff, _ := supportStaffSecurityFixture(t, f, "moderator")
	require.Equal(t, 200, f.request(http.MethodPost, "/api/admin/support/reply", supportBody("Reply with opt-out", uuid.NewString(), sent.Message.TicketID), staff).Code)
	_, err = f.f.DB.Exec(`INSERT INTO benefit_preferences(user_id,support,changed_at) VALUES($1,false,NOW())`, userID)
	require.NoError(t, err)
	now := time.Now().UTC()
	sender := &supportReplyEmailCapture{}
	worker := &canonicalSupportReplyDelivery{db: f.f.DB, smtp: sender, now: func() time.Time { return now }}
	require.NoError(t, worker.Tick(t.Context()))
	require.Zero(t, sender.sends)
	var cancelled int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM support_notification_outbox WHERE user_id=$1 AND state='cancelled'`, userID).Scan(&cancelled))
	require.Equal(t, 1, cancelled)

	// A later reply remains retryable when SMTP fails; no raw SMTP error is stored.
	_, err = f.f.DB.Exec(`UPDATE benefit_preferences SET support=true WHERE user_id=$1`, userID)
	require.NoError(t, err)
	require.Equal(t, 200, f.request(http.MethodPost, "/api/admin/support/reply", supportBody("Retry me", uuid.NewString(), sent.Message.TicketID), staff).Code)
	sender.err = errors.New("private smtp detail")
	worker.now = func() time.Time { return now.Add(3 * time.Minute) }
	require.Error(t, worker.Tick(t.Context()))
	var state string
	require.NoError(t, f.f.DB.QueryRow(`SELECT state FROM support_notification_outbox WHERE user_id=$1 AND state='pending' ORDER BY created_at DESC LIMIT 1`, userID).Scan(&state))
	require.Equal(t, "pending", state)
}
