package config

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"remnawave-fusion/internal/auth"
	"strconv"
	"strings"
)

func ValidateBootstrapPassword(value string) error {
	if len([]byte(value)) < 12 || len([]byte(value)) > 72 {
		return errors.New("ADMIN_PASSWORD must contain 12..72 bytes")
	}
	return nil
}

// Explicit independent 256-bit keys, never an implicit JWT-derived fallback.
func LoadMFAKeyring() (*auth.MFAKeyring, error) {
	return ParseMFAKeyring(os.Getenv("MFA_ACTIVE_KEY_ID"), os.Getenv("MFA_ENCRYPTION_KEYS"))
}
func ParseMFAKeyring(active, raw string) (*auth.MFAKeyring, error) {
	d := json.NewDecoder(strings.NewReader(raw))
	v, e := d.Token()
	if e != nil || v != json.Delim('{') {
		return nil, auth.ErrMFAKey
	}
	keys := map[string]string{}
	for d.More() {
		v, e = d.Token()
		id, ok := v.(string)
		if e != nil || !ok {
			return nil, auth.ErrMFAKey
		}
		if _, ok = keys[id]; ok {
			return nil, auth.ErrMFAKey
		}
		var value string
		if d.Decode(&value) != nil {
			return nil, auth.ErrMFAKey
		}
		keys[id] = value
	}
	if _, e = d.Token(); e != nil {
		return nil, auth.ErrMFAKey
	}
	if _, e = d.Token(); !errors.Is(e, io.EOF) {
		return nil, auth.ErrMFAKey
	}
	return auth.NewMFAKeyring(active, keys)
}

// There are no production defaults. The explicit operator profile must be
// shorter than the rejected 23-hour replay and may not extend legacy 7d sessions.
func TelegramSessionPolicy(bot, exchange, session string) (int, int, error) {
	if strings.TrimSpace(bot) == "" && exchange == "" && session == "" {
		return 0, 0, nil
	}
	a, e1 := strconv.Atoi(exchange)
	b, e2 := strconv.Atoi(session)
	if e1 != nil || e2 != nil || a <= 0 || a >= 23*3600 || b < a || b > 7*86400 {
		return 0, 0, errors.New("explicit Telegram exchange/session policy required")
	}
	return a, b, nil
}

func ActivityRetentionPolicy(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	} // Explicitly unknown: collection/purge stay disabled.
	days, e := strconv.Atoi(raw)
	if e != nil || days <= 0 || days > 106751 {
		return 0, errors.New("ACTIVITY_RETENTION_DAYS must be explicit positive bounded days")
	}
	return days, nil
}
