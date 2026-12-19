package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"regexp"
	"strings"
)

var ErrMFAKey = errors.New("mfa_key_configuration_invalid")
var ErrMFARecovery = errors.New("mfa_recovery_required")
var keyIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// MFAKeyring is immutable after construction. No key is derived from JWT keys.
// Key versions must remain available until all records and retained backups have
// been rewrapped and an independently tested recovery copy exists.
type MFAKeyring struct {
	active string
	keys   map[string][32]byte
}

func NewMFAKeyring(active string, encoded map[string]string) (*MFAKeyring, error) {
	if !keyIDPattern.MatchString(active) || len(encoded) == 0 {
		return nil, ErrMFAKey
	}
	r := &MFAKeyring{active: active, keys: make(map[string][32]byte, len(encoded))}
	for id, value := range encoded {
		if !keyIDPattern.MatchString(id) {
			return nil, ErrMFAKey
		}
		raw, e := base64.StdEncoding.Strict().DecodeString(value)
		if e != nil || len(raw) != 32 {
			return nil, ErrMFAKey
		}
		var key [32]byte
		copy(key[:], raw)
		r.keys[id] = key
	}
	if _, ok := r.keys[active]; !ok {
		return nil, ErrMFAKey
	}
	return r, nil
}
func (r *MFAKeyring) cipher(id string) (cipher.AEAD, error) {
	if r == nil {
		return nil, ErrMFARecovery
	}
	key, ok := r.keys[id]
	if !ok {
		return nil, ErrMFARecovery
	}
	block, e := aes.NewCipher(key[:])
	if e != nil {
		return nil, ErrMFARecovery
	}
	return cipher.NewGCM(block)
}
func mfaAAD(version, subject string) []byte {
	return []byte("fusion/admin_mfa/v1/" + version + "/" + subject)
}
func (r *MFAKeyring) Encrypt(subject, value string) (string, error) {
	if r == nil || subject == "" || value == "" {
		return "", ErrMFARecovery
	}
	g, e := r.cipher(r.active)
	if e != nil {
		return "", e
	}
	nonce := make([]byte, g.NonceSize())
	if _, e = io.ReadFull(rand.Reader, nonce); e != nil {
		return "", ErrMFARecovery
	}
	return "mfa1:" + r.active + ":" + base64.RawStdEncoding.EncodeToString(g.Seal(nonce, nonce, []byte(value), mfaAAD(r.active, subject))), nil
}
func (r *MFAKeyring) Decrypt(subject, envelope string) (string, error) {
	p := strings.Split(envelope, ":")
	if subject == "" || len(p) != 3 || p[0] != "mfa1" {
		return "", ErrMFARecovery
	}
	g, e := r.cipher(p[1])
	if e != nil {
		return "", ErrMFARecovery
	}
	b, e := base64.RawStdEncoding.Strict().DecodeString(p[2])
	if e != nil || len(b) < g.NonceSize()+g.Overhead() {
		return "", ErrMFARecovery
	}
	plain, e := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], mfaAAD(p[1], subject))
	if e != nil || len(plain) == 0 {
		return "", ErrMFARecovery
	}
	return string(plain), nil
}
func (r *MFAKeyring) Rewrap(subject, envelope string) (string, error) {
	v, e := r.Decrypt(subject, envelope)
	if e != nil {
		return "", e
	}
	return r.Encrypt(subject, v)
}

// SecretValues supports the process redactor. It never serializes the ring.
func (r *MFAKeyring) SecretValues() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(r.keys))
	for _, v := range r.keys {
		out = append(out, base64.StdEncoding.EncodeToString(v[:]))
	}
	return out
}

func (*MFAKeyring) String() string   { return "[MFA keyring redacted]" }
func (*MFAKeyring) GoString() string { return "[MFA keyring redacted]" }
func (r *MFAKeyring) IndependentFrom(values ...string) bool {
	if r == nil {
		return false
	}
	for _, key := range r.keys {
		for _, v := range values {
			if string(key[:]) == v || base64.StdEncoding.EncodeToString(key[:]) == v {
				return false
			}
		}
	}
	return true
}

// RewrapLegacyMFA is exclusively for an explicitly invoked offline recovery
// tool. Live login never attempts legacy/JWT-key decryption.
func (r *MFAKeyring) RewrapLegacyMFA(subject, envelope, retiredKey string) (string, error) {
	if len(retiredKey) < 32 || strings.HasPrefix(envelope, "mfa1:") {
		return "", ErrMFARecovery
	}
	v, e := DecryptSecret(envelope, retiredKey)
	if e != nil {
		return "", ErrMFARecovery
	}
	return r.Encrypt(subject, v)
}
