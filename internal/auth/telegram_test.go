package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/google/uuid"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

func signTelegram(v url.Values, token string) string {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := []string{}
	for _, k := range keys {
		lines = append(lines, k+"="+v.Get(k))
	}
	key := hmac.New(sha256.New, []byte("WebAppData"))
	key.Write([]byte(token))
	mac := hmac.New(sha256.New, key.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	v.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return v.Encode()
}
func TestTelegramAssertionFreshnessBoundaries(t *testing.T) {
	now := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	token := "fixture-not-a-live-bot-token"
	cases := []struct {
		name string
		age  time.Duration
		ok   bool
	}{{"fresh", 0, true}, {"inside_short_TTL", 299 * time.Second, true}, {"exact_TTL", 300 * time.Second, false}, {"23_hour_replay", 23 * time.Hour, false}, {"future_one_second", -time.Second, false}, {"leap_midnight", time.Second, true}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := url.Values{"auth_date": {fmt.Sprint(now.Add(-c.age).Unix())}, "user": {`{"id":12345,"first_name":"synthetic"}`}}
			u, e := ValidateTelegramAssertion(signTelegram(v, token), token, now, 5*time.Minute, "")
			if (e == nil) != c.ok {
				t.Fatal("incorrect freshness result", e)
			}
			if c.ok && (u.ID != 12345 || u.AuthDate.IsZero() || len(u.Family) != 64) {
				t.Fatal("missing signed provenance")
			}
		})
	}
	for _, test := range []string{"duplicate_field", "bad_signature", "wrong_bot", "missing_date", "invalid_date", "missing_identity"} {
		t.Run(test, func(t *testing.T) {
			v := url.Values{"auth_date": {fmt.Sprint(now.Unix())}, "user": {`{"id":12345}`}}
			actualToken := token
			switch test {
			case "missing_date":
				v.Del("auth_date")
			case "invalid_date":
				v.Set("auth_date", "not-a-date")
			case "missing_identity":
				v.Set("user", `{}`)
			}
			raw := signTelegram(v, token)
			switch test {
			case "duplicate_field":
				raw += "&auth_date=" + fmt.Sprint(now.Unix())
			case "bad_signature":
				raw = strings.Replace(raw, "synthetic", "changed", 1)
				v.Set("hash", strings.Repeat("0", 64))
				raw = v.Encode()
			case "wrong_bot":
				actualToken = "different-test-only-token"
			}
			if _, e := ValidateTelegramAssertion(raw, actualToken, now, 5*time.Minute, ""); e == nil {
				t.Fatal("invalid assertion accepted")
			}
		})
	}
	if _, e := ValidateTelegramAssertion("", token, now, 0, ""); e != ErrTelegramPolicy {
		t.Fatal("implicit exchange TTL")
	}
}
func TestMiniAppImmutableSessionFamily(t *testing.T) {
	now := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	token := "fixture-not-a-live-bot-token"
	raw := signTelegram(url.Values{"auth_date": {fmt.Sprint(now.Unix())}, "user": {`{"id":12345}`}}, token)
	u, e := ValidateTelegramAssertion(raw, token, now, 5*time.Minute, "")
	if e != nil {
		t.Fatal(e)
	}
	// Reordering query parameters cannot manufacture another family.
	parsed, _ := url.ParseQuery(raw)
	reordered := "user=" + url.QueryEscape(parsed.Get("user")) + "&hash=" + parsed.Get("hash") + "&auth_date=" + parsed.Get("auth_date")
	again, e := ValidateTelegramAssertion(reordered, token, now, 5*time.Minute, "")
	if e != nil || again.Family != u.Family {
		t.Fatal("query order changed family", e)
	}
	owner := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	key := strings.Repeat("j", 32)
	expiry := now.Add(24 * time.Hour)
	first, e := GenerateMiniAppJWT(key, owner, u.Family, u.AuthDate, expiry)
	if e != nil {
		t.Fatal(e)
	}
	second, e := GenerateMiniAppJWT(key, owner, u.Family, u.AuthDate, expiry)
	if e != nil || first != second {
		t.Fatal("reload created another revocation token")
	}
	c, e := ValidateUserJWTAt(first, key, now)
	if e != nil || !c.SessionIssuedAt().Equal(u.AuthDate) || !c.ExpiresAt.Time.Equal(expiry) || c.Email != "" {
		t.Fatal("unanchored session", e)
	}
	later := now.Add(23 * time.Hour)
	if _, e = ValidateTelegramAssertion(raw, token, later, 5*time.Minute, ""); e == nil {
		t.Fatal("old assertion issued a session")
	}
	if _, e = ValidateUserJWTAt(first, key, later); e != nil {
		t.Fatal("resume precondition not satisfied", e)
	}
	if _, e = ValidateTelegramAssertion(raw, token, later, 5*time.Minute, u.Family); e != nil {
		t.Fatal("same assertion unable to resume a separately validated live session", e)
	}
	if _, e = ValidateTelegramAssertion(raw, token, later, 5*time.Minute, "foreign-family"); e == nil {
		t.Fatal("foreign assertion family resumed")
	}
	if _, e = ValidateUserJWTAt(first, key, expiry); e == nil {
		t.Fatal("exact expiry accepted")
	}
}
