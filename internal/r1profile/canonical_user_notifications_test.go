package r1profile

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCanonicalUserNotificationPreferencesPersistAndGateMarketingConsent(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := f.mini(t, 774411)
	complete := f.request("POST", "/api/user/onboarding/complete", "", cookie)
	require.Equal(t, http.StatusOK, complete.Code, complete.Body.String())
	profile := f.request("GET", "/api/user/me", "", cookie)
	require.Equal(t, http.StatusOK, profile.Code, profile.Body.String())
	require.Contains(t, profile.Body.String(), `"onboarding_completed":true`)
	loaded := f.request("GET", "/api/user/notifications", "", cookie)
	require.Equal(t, http.StatusOK, loaded.Code, loaded.Body.String())
	var prefs userNotificationDTO
	require.NoError(t, json.Unmarshal(loaded.Body.Bytes(), &prefs))
	require.True(t, prefs.Reminders)
	require.True(t, prefs.Traffic)
	require.True(t, prefs.Support)
	require.False(t, prefs.Marketing)
	tz := f.request("POST", "/api/user/notifications/timezone", `{"timezone":"Europe/Moscow"}`, cookie)
	require.Equal(t, http.StatusOK, tz.Code, tz.Body.String())
	require.NoError(t, json.Unmarshal(tz.Body.Bytes(), &prefs))
	require.Equal(t, "Europe/Moscow", prefs.Timezone)
	updated := f.request("PUT", "/api/user/notifications", `{"reminders":false,"traffic":true,"support":false,"marketing":false,"timezone":"Europe/Moscow","quiet_hours":true,"quiet_start":23,"quiet_end":7}`, cookie)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &prefs))
	require.False(t, prefs.Reminders)
	require.True(t, prefs.Traffic)
	require.False(t, prefs.Support)
	require.True(t, prefs.QuietHours)
	denied := f.request("PUT", "/api/user/notifications", `{"reminders":true,"traffic":true,"support":true,"marketing":true,"timezone":"Europe/Moscow","quiet_hours":false,"quiet_start":22,"quiet_end":8}`, cookie)
	require.Equal(t, http.StatusConflict, denied.Code, denied.Body.String())
	loaded = f.request("GET", "/api/user/notifications", "", cookie)
	require.Equal(t, http.StatusOK, loaded.Code, loaded.Body.String())
	require.NoError(t, json.Unmarshal(loaded.Body.Bytes(), &prefs))
	require.False(t, prefs.Marketing, "rejected marketing opt-in must not partially update preferences")
}

func TestCanonicalNotificationOpenRequiresOwnDeliveredClickToken(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	ownerCookie, _ := f.mini(t, 774412)
	otherCookie, _ := f.mini(t, 774413)
	var owner, other string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=774412`).Scan(&owner))
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=774413`).Scan(&other))
	ownerToken, otherToken, pendingToken := "70000000-0000-4000-8000-000000000001", "70000000-0000-4000-8000-000000000002", "70000000-0000-4000-8000-000000000003"
	for i, item := range []struct {
		user, token string
		delivered   bool
	}{{owner, ownerToken, true}, {other, otherToken, true}, {owner, pendingToken, false}} {
		var delivered any
		if item.delivered {
			delivered = f.now
		}
		_, err := f.f.DB.Exec(`INSERT INTO notification_outbox(event_key,user_id,click_token,delivered_at) VALUES($1,$2,$3,$4)`, fmt.Sprintf("fixture-%d", i), item.user, item.token, delivered)
		require.NoError(t, err)
	}
	open := func(cookie *http.Cookie, token string) *httptest.ResponseRecorder {
		raw, e := json.Marshal(map[string]string{"token": token})
		require.NoError(t, e)
		return f.request("POST", "/api/user/notifications/open", string(raw), cookie)
	}
	require.Equal(t, http.StatusOK, open(ownerCookie, ownerToken).Code)
	require.Equal(t, http.StatusOK, open(ownerCookie, otherToken).Code)
	require.Equal(t, http.StatusOK, open(ownerCookie, pendingToken).Code)
	var ownClicked, otherClicked, pendingClicked bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT clicked_at IS NOT NULL FROM notification_outbox WHERE click_token=$1`, ownerToken).Scan(&ownClicked))
	require.NoError(t, f.f.DB.QueryRow(`SELECT clicked_at IS NOT NULL FROM notification_outbox WHERE click_token=$1`, otherToken).Scan(&otherClicked))
	require.NoError(t, f.f.DB.QueryRow(`SELECT clicked_at IS NOT NULL FROM notification_outbox WHERE click_token=$1`, pendingToken).Scan(&pendingClicked))
	require.True(t, ownClicked)
	require.False(t, otherClicked)
	require.False(t, pendingClicked)
	require.Equal(t, http.StatusOK, open(otherCookie, otherToken).Code)
	require.NoError(t, f.f.DB.QueryRow(`SELECT clicked_at IS NOT NULL FROM notification_outbox WHERE click_token=$1`, otherToken).Scan(&otherClicked))
	require.True(t, otherClicked)
}
