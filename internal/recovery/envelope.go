// Package recovery implements sealed recovery records. Encryption protects
// confidentiality/integrity; it is never evidence of a payment or account claim.
package recovery

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"math/big"
)

var ErrInvalid = errors.New("capsule_invalid")
var ErrDecrypt = errors.New("capsule_decryption_failed")

const MaxPlaintext = 1 << 20
const MaxEnvelope = 2 << 20

type Binding struct{ OrderID, AttemptID, Stage string }

func canonicalUUID(v string) bool {
	id, e := uuid.Parse(v)
	return e == nil && id != uuid.Nil && id.String() == v
}
func (b Binding) valid() bool {
	if !canonicalUUID(b.OrderID) {
		return false
	}
	switch b.Stage {
	case "prepared", "security_intent":
		return b.AttemptID == ""
	case "create_intent", "transaction":
		return canonicalUUID(b.AttemptID)
	}
	return false
}

type wireEnvelope struct {
	Version     int    `json:"version"`
	OrderID     string `json:"order_id"`
	AttemptID   string `json:"attempt_id"`
	Stage       string `json:"stage"`
	KeyID       string `json:"key_id"`
	LogicalHash string `json:"logical_hash"`
	WrappedKey  []byte `json:"wrapped_key"`
	Nonce       []byte `json:"nonce"`
	Payload     []byte `json:"payload"`
}
type Envelope struct{ wire wireEnvelope }

func (e Envelope) Binding() Binding    { return Binding{e.wire.OrderID, e.wire.AttemptID, e.wire.Stage} }
func (e Envelope) KeyID() string       { return e.wire.KeyID }
func (e Envelope) LogicalHash() string { return e.wire.LogicalHash }
func (e Envelope) Bytes() []byte       { raw, _ := json.Marshal(e.wire); return raw }
func digest(raw []byte) string         { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func (e Envelope) CipherHash() string  { return digest(e.Bytes()) }
func validHash(v string) bool {
	raw, err := hex.DecodeString(v)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == v
}
func (e Envelope) valid() bool {
	return e.wire.Version == 1 && e.Binding().valid() && validHash(e.KeyID()) && validHash(e.LogicalHash()) && len(e.wire.WrappedKey) >= 384 && len(e.wire.WrappedKey) <= 1024 && len(e.wire.Nonce) == 12 && len(e.wire.Payload) > 80 && len(e.wire.Payload) <= MaxPlaintext+80
}
func (e Envelope) aad() []byte {
	raw, _ := json.Marshal([]any{"fusion:recovery:v1", e.wire.Version, e.wire.OrderID, e.wire.AttemptID, e.wire.Stage, e.wire.KeyID, e.wire.LogicalHash})
	return raw
}
func DecodeEnvelope(raw []byte) (Envelope, error) {
	if len(raw) == 0 || len(raw) > MaxEnvelope {
		return Envelope{}, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return Envelope{}, ErrInvalid
	}
	allowed := map[string]bool{"version": true, "order_id": true, "attempt_id": true, "stage": true, "key_id": true, "logical_hash": true, "wrapped_key": true, "nonce": true, "payload": true}
	seen := map[string]bool{}
	for d.More() {
		key, e := d.Token()
		if e != nil {
			return Envelope{}, ErrInvalid
		}
		name, ok := key.(string)
		if !ok || !allowed[name] || seen[name] {
			return Envelope{}, ErrInvalid
		}
		seen[name] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return Envelope{}, ErrInvalid
		}
	}
	if _, err = d.Token(); err != nil {
		return Envelope{}, ErrInvalid
	}
	if err = d.Decode(new(any)); !errors.Is(err, io.EOF) || len(seen) != len(allowed) {
		return Envelope{}, ErrInvalid
	}
	var wire wireEnvelope
	if json.Unmarshal(raw, &wire) != nil {
		return Envelope{}, ErrInvalid
	}
	out := Envelope{wire}
	if !out.valid() {
		return Envelope{}, ErrInvalid
	}
	return out, nil
}
func publicKeyID(key *rsa.PublicKey) (string, error) {
	if key == nil || key.N == nil || key.N.BitLen() < 3072 || key.N.BitLen() > 8192 || key.E < 3 || key.E%2 == 0 {
		return "", ErrInvalid
	}
	raw, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return "", ErrInvalid
	}
	return digest(raw), nil
}

// Sealer holds a public encryption key and a dedicated index-MAC key, never
// a private restore/MFA/JWT key. Restore keys belong off-node.
type Sealer struct {
	public   rsa.PublicKey
	keyID    string
	random   io.Reader
	indexKey [32]byte
}

func NewSealer(key *rsa.PublicKey, indexKey []byte) (*Sealer, error) {
	if !validIndexKey(indexKey) {
		return nil, ErrInvalid
	}
	id, err := publicKeyID(key)
	if err != nil {
		return nil, err
	}
	out := &Sealer{public: rsa.PublicKey{N: new(big.Int).Set(key.N), E: key.E}, keyID: id, random: rand.Reader}
	copy(out.indexKey[:], indexKey)
	return out, nil
}
func validIndexKey(key []byte) bool {
	if len(key) != 32 {
		return false
	}
	var nonzero byte
	for _, b := range key {
		nonzero |= b
	}
	return nonzero != 0
}
func logicalDigest(key []byte, b Binding, plain []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("fusion:recovery:content:v1\x00"))
	binding, _ := json.Marshal([]string{b.OrderID, b.AttemptID, b.Stage})
	m.Write(binding)
	m.Write([]byte{0})
	m.Write(plain)
	return hex.EncodeToString(m.Sum(nil))
}
func (Sealer) String() string   { return "[private recovery sealer]" }
func (Sealer) GoString() string { return "[private recovery sealer]" }
func (s *Sealer) Seal(binding Binding, plaintext []byte) (Envelope, error) {
	if s == nil || s.random == nil || s.public.N == nil || !validIndexKey(s.indexKey[:]) || !validHash(s.keyID) || !binding.valid() || len(plaintext) == 0 || len(plaintext) > MaxPlaintext {
		return Envelope{}, ErrInvalid
	}
	e := Envelope{wireEnvelope{Version: 1, OrderID: binding.OrderID, AttemptID: binding.AttemptID, Stage: binding.Stage, KeyID: s.keyID, LogicalHash: logicalDigest(s.indexKey[:], binding, plaintext)}}
	secret := make([]byte, 32)
	defer clear(secret)
	if _, err := io.ReadFull(s.random, secret); err != nil {
		return Envelope{}, ErrInvalid
	}
	block, err := aes.NewCipher(secret)
	if err != nil {
		return Envelope{}, ErrInvalid
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return Envelope{}, ErrInvalid
	}
	e.wire.Nonce = make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(s.random, e.wire.Nonce); err != nil {
		return Envelope{}, ErrInvalid
	}
	e.wire.WrappedKey, err = rsa.EncryptOAEP(sha256.New(), s.random, &s.public, secret, e.aad())
	if err != nil {
		return Envelope{}, ErrInvalid
	}
	frame := make([]byte, 64+len(plaintext))
	defer clear(frame)
	copy(frame[:32], s.indexKey[:])
	sum := sha256.Sum256(plaintext)
	copy(frame[32:64], sum[:])
	copy(frame[64:], plaintext)
	e.wire.Payload = gcm.Seal(nil, e.wire.Nonce, frame, e.aad())
	return e, nil
}

// OpenUnverified is an OFFLINE restore primitive. Callers must still validate
// capsule/purchased-term schema, owner mapping, merchant facts and recovery epoch.
func OpenUnverified(key *rsa.PrivateKey, e Envelope) ([]byte, error) {
	if key == nil || !e.valid() {
		return nil, ErrDecrypt
	}
	id, err := publicKeyID(&key.PublicKey)
	if err != nil || id != e.KeyID() {
		return nil, ErrDecrypt
	}
	secret, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, key, e.wire.WrappedKey, e.aad())
	if err != nil || len(secret) != 32 {
		return nil, ErrDecrypt
	}
	defer clear(secret)
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, ErrDecrypt
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(e.wire.Nonce) != gcm.NonceSize() {
		return nil, ErrDecrypt
	}
	frame, err := gcm.Open(nil, e.wire.Nonce, e.wire.Payload, e.aad())
	if err != nil || len(frame) <= 64 {
		return nil, ErrDecrypt
	}
	defer clear(frame)
	sum := sha256.Sum256(frame[64:])
	if !validIndexKey(frame[:32]) || !hmac.Equal(sum[:], frame[32:64]) || !hmac.Equal([]byte(logicalDigest(frame[:32], e.Binding(), frame[64:])), []byte(e.LogicalHash())) {
		return nil, ErrDecrypt
	}
	return append([]byte(nil), frame[64:]...), nil
}
