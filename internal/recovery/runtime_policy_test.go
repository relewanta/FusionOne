package recovery

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRecoveryApprovedDurationAndPublicOnlyProfile(t *testing.T) {
	// Disposable in-memory fixture key, never the owner's actual recovery key.
	key, _ := keyFixture(t)
	raw, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: raw})
	id, err := publicKeyID(&key.PublicKey)
	require.NoError(t, err)
	p := RuntimePolicy{PublicKeyPEM: pub, PublicKeyID: id, OwnerCustodyRef: "synthetic-owner-custody-not-proof", DataPolicyRef: "VAULT-01"}
	s, err := NewRuntimeSealer(p, bytes.Repeat([]byte{7}, 32))
	require.NoError(t, err)
	require.NotNil(t, s)
	for name, change := range map[string]func(*RuntimePolicy){
		"private_pem": func(v *RuntimePolicy) {
			v.PublicKeyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
		},
		"trailing_material": func(v *RuntimePolicy) { v.PublicKeyPEM = append(append([]byte(nil), pub...), pub...) },
		"leading_material":  func(v *RuntimePolicy) { v.PublicKeyPEM = append([]byte("discarded secret prefix\n"), pub...) },
		"wrong_pin":         func(v *RuntimePolicy) { v.PublicKeyID = string(bytes.Repeat([]byte{'0'}, 64)) },
		"missing_custody":   func(v *RuntimePolicy) { v.OwnerCustodyRef = "" },
		"missing_policy":    func(v *RuntimePolicy) { v.DataPolicyRef = "" },
	} {
		t.Run(name, func(t *testing.T) {
			v := p
			change(&v)
			_, err := NewRuntimeSealer(v, bytes.Repeat([]byte{7}, 32))
			require.ErrorIs(t, err, ErrPolicyRequired)
		})
	}
	require.NotContains(t, fmt.Sprintf("%+v %#v", p, p), string(pub))
}
