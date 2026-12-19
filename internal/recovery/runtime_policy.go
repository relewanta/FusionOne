package recovery

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
)

// RuntimePublicKey accepts exactly one public PEM and pins its fingerprint to
// trusted server configuration. No restore private key/file is accepted, loaded,
// generated or stored. Custody approval is not evidence of an actual owner drill.
func RuntimePublicKey(raw []byte, expectedKeyID string) (*rsa.PublicKey, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || len(trimmed) > 16*1024 || !bytes.HasPrefix(trimmed, []byte("-----BEGIN PUBLIC KEY-----")) {
		return nil, ErrPolicyRequired
	}
	block, rest := pem.Decode(trimmed)
	if block == nil || block.Type != "PUBLIC KEY" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, ErrPolicyRequired
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, ErrPolicyRequired
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, ErrPolicyRequired
	}
	id, err := publicKeyID(key)
	if err != nil || !validHash(expectedKeyID) || id != expectedKeyID {
		return nil, ErrPolicyRequired
	}
	return key, nil
}

// A runtime profile contains only public material and references to the owner's
// off-VPS custody. It performs no filesystem/network access or key generation.
type RuntimePolicy struct {
	PublicKeyPEM    []byte
	PublicKeyID     string
	OwnerCustodyRef string
	DataPolicyRef   string
}

func NewRuntimeSealer(p RuntimePolicy, indexMACKey []byte) (*Sealer, error) {
	if p.DataPolicyRef != "VAULT-01" || strings.TrimSpace(p.OwnerCustodyRef) == "" {
		return nil, ErrPolicyRequired
	}
	key, err := RuntimePublicKey(p.PublicKeyPEM, p.PublicKeyID)
	if err != nil {
		return nil, err
	}
	return NewSealer(key, indexMACKey)
}

func (RuntimePolicy) String() string   { return "[public-only recovery runtime policy]" }
func (RuntimePolicy) GoString() string { return "[public-only recovery runtime policy]" }
