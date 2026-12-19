package auth

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func fixtureKey(v byte) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(v), 32)))
}
func TestMFAKeyringRotationRecoveryAndBinding(t *testing.T) {
	old, e := NewMFAKeyring("v1", map[string]string{"v1": fixtureKey('a')})
	if e != nil {
		t.Fatal(e)
	}
	secret := "JBSWY3DPEHPK3PXP"
	wrapped, e := old.Encrypt("123", secret)
	if e != nil {
		t.Fatal(e)
	}
	rotating, e := NewMFAKeyring("v2", map[string]string{"v1": fixtureKey('a'), "v2": fixtureKey('b')})
	if e != nil {
		t.Fatal(e)
	}
	plain, e := rotating.Decrypt("123", wrapped)
	if e != nil || plain != secret {
		t.Fatal("old version lost", e)
	}
	next, e := rotating.Rewrap("123", wrapped)
	if e != nil || !strings.HasPrefix(next, "mfa1:v2:") {
		t.Fatal(e)
	}
	onlyNew, _ := NewMFAKeyring("v2", map[string]string{"v2": fixtureKey('b')})
	if _, e = onlyNew.Decrypt("123", next); e != nil {
		t.Fatal(e)
	}
	if _, e = onlyNew.Decrypt("123", wrapped); !errors.Is(e, ErrMFARecovery) {
		t.Fatal("missing key accepted")
	}
	if _, e = rotating.Decrypt("124", wrapped); !errors.Is(e, ErrMFARecovery) {
		t.Fatal("foreign admin secret accepted")
	}
	if _, e = rotating.Decrypt("123", strings.Replace(wrapped, "mfa1:v1:", "mfa1:v2:", 1)); e == nil {
		t.Fatal("version substitution accepted")
	}
	if strings.Contains(fmt.Sprintf("%+v %#v", rotating, rotating), fixtureKey('a')) {
		t.Fatal("ring logging reveals keys")
	}
	// Restoring an old envelope + independently retained version restores TOTP.
	restored, _ := NewMFAKeyring("v1", map[string]string{"v1": fixtureKey('a')})
	v, e := restored.Decrypt("123", wrapped)
	if e != nil {
		t.Fatal(e)
	}
	clock := time.Unix(1800000000, 0)
	code, _ := TOTP(secret, clock.Unix()/30)
	if _, ok := ValidateTOTP(v, code, clock); !ok {
		t.Fatal("recovered second factor invalid")
	}
	jwtA, e := GenerateJWT(strings.Repeat("j", 32), 123, "fixture", "admin")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ValidateJWT(jwtA, strings.Repeat("z", 32)); e == nil {
		t.Fatal("old JWT accepted after rotation")
	}
	if _, e = restored.Decrypt("123", wrapped); e != nil {
		t.Fatal("JWT rotation changed MFA decrypt")
	}
}
func TestMFAKeyringInvalidInputs(t *testing.T) {
	for _, c := range []struct {
		id   string
		keys map[string]string
	}{{"", nil}, {"v1", nil}, {"v1", map[string]string{"v2": fixtureKey('a')}}, {"../v1", map[string]string{"../v1": fixtureKey('a')}}, {"v1", map[string]string{"v1": "not-base64"}}, {"v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte("short"))}}} {
		if _, e := NewMFAKeyring(c.id, c.keys); !errors.Is(e, ErrMFAKey) {
			t.Fatal("invalid keyring accepted")
		}
	}
	ring, _ := NewMFAKeyring("v1", map[string]string{"v1": fixtureKey('a')})
	for _, v := range []string{"", "legacy-unversioned", "mfa1:absent:eA", "mfa1:v1:eA", "mfa1:v1:!!"} {
		if _, e := ring.Decrypt("123", v); !errors.Is(e, ErrMFARecovery) {
			t.Fatal("invalid envelope accepted")
		}
	}
	if ring.IndependentFrom(strings.Repeat("a", 32)) || ring.IndependentFrom(fixtureKey('a')) {
		t.Fatal("JWT key reuse permitted")
	}
	legacyKey := strings.Repeat("l", 32)
	old, e := EncryptSecret("JBSWY3DPEHPK3PXP", legacyKey)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ring.Decrypt("123", old); !errors.Is(e, ErrMFARecovery) {
		t.Fatal("live implicit legacy fallback")
	}
	converted, e := ring.RewrapLegacyMFA("123", old, legacyKey)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ring.Decrypt("123", converted); e != nil {
		t.Fatal(e)
	}
}
