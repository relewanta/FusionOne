package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var ErrTelegramAssertion = errors.New("telegram_assertion_invalid")
var ErrTelegramPolicy = errors.New("telegram_exchange_policy_required")

type TelegramUser struct {
	ID        int64     `json:"id"`
	FirstName string    `json:"first_name"`
	LastName  string    `json:"last_name"`
	Username  string    `json:"username"`
	AuthDate  time.Time `json:"-"`
	Family    string    `json:"-"`
}

// Empty resumeFamily always requires a fresh exchange. A nonempty value may
// ONLY come from a currently valid, unrevoked signed session of this user.
// It allows reading the same WebView assertion, never issuing/renewing a JWT.
func ValidateTelegramAssertion(raw, botToken string, now time.Time, ttl time.Duration, resumeFamily string) (*TelegramUser, error) {
	if ttl <= 0 || ttl >= 23*time.Hour || now.IsZero() {
		return nil, ErrTelegramPolicy
	}
	if strings.TrimSpace(botToken) == "" || len(raw) > 32768 {
		return nil, ErrTelegramAssertion
	}
	parsed, e := url.ParseQuery(raw)
	if e != nil {
		return nil, ErrTelegramAssertion
	}
	for _, v := range parsed {
		if len(v) != 1 {
			return nil, ErrTelegramAssertion
		}
	}
	signature, e := hex.DecodeString(parsed.Get("hash"))
	if e != nil || len(signature) != sha256.Size {
		return nil, ErrTelegramAssertion
	}
	parsed.Del("hash")
	date, e := strconv.ParseInt(parsed.Get("auth_date"), 10, 64)
	if e != nil || date <= 0 {
		return nil, ErrTelegramAssertion
	}
	asserted := time.Unix(date, 0).UTC()
	if asserted.After(now) {
		return nil, ErrTelegramAssertion
	}
	keys := make([]string, 0, len(parsed))
	for k := range parsed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+parsed.Get(k))
	}
	keyMac := hmac.New(sha256.New, []byte("WebAppData"))
	keyMac.Write([]byte(botToken))
	mac := hmac.New(sha256.New, keyMac.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	if !hmac.Equal(mac.Sum(nil), signature) {
		return nil, ErrTelegramAssertion
	}
	familyDigest := sha256.Sum256(signature)
	family := hex.EncodeToString(familyDigest[:])
	if resumeFamily != "" {
		if !hmac.Equal([]byte(resumeFamily), []byte(family)) {
			return nil, ErrTelegramAssertion
		}
	} else if now.Sub(asserted) >= ttl {
		return nil, ErrTelegramAssertion
	}
	var u TelegramUser
	if json.Unmarshal([]byte(parsed.Get("user")), &u) != nil || u.ID <= 0 {
		return nil, ErrTelegramAssertion
	}
	u.AuthDate = asserted
	u.Family = family
	return &u, nil
}
