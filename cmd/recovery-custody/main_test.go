package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/recovery"
	"strings"
	"testing"
)

func TestCustodyDrill(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	priv, _ := x509.MarshalPKCS8PrivateKey(key)
	private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv})
	root := t.TempDir()
	pubPath := filepath.Join(root, "public.pem")
	envPath := filepath.Join(root, "drill.json")
	if err := os.WriteFile(pubPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}), 0600); err != nil {
		t.Fatal(err)
	}
	challenge := strings.Repeat("a1", 32)
	id := sum(pub)
	args := []string{"seal", "--public-key", pubPath, "--key-id", id, "--challenge", challenge}
	var sealed bytes.Buffer
	if err := run(args, strings.NewReader(""), &sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed.Bytes(), []byte(challenge)) {
		t.Fatal("plaintext exposed")
	}
	if err := os.WriteFile(envPath, sealed.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	open := []string{"open", "--envelope", envPath, "--key-id", id, "--challenge", challenge}
	var proof bytes.Buffer
	if err := run(open, bytes.NewReader(private), &proof); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(proof.String(), "PASS_SYNTHETIC_DECRYPT_ONLY") || strings.Contains(proof.String(), challenge) || strings.Contains(proof.String(), "PRIVATE KEY") {
		t.Fatal("unsafe/incomplete proof")
	}
	// Challenge replay mismatch, wrong pinned key and malformed/private input.
	for _, change := range []struct {
		index int
		value string
	}{{6, strings.Repeat("b2", 32)}, {4, strings.Repeat("0", 64)}, {6, "a"}} {
		bad := append([]string(nil), open...)
		bad[change.index] = change.value
		var out bytes.Buffer
		if run(bad, bytes.NewReader(private), &out) == nil || out.Len() != 0 {
			t.Fatal("invalid proof accepted")
		}
	}
	for _, bad := range [][]byte{nil, append(append([]byte(nil), private...), private...), pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), []byte(strings.Repeat("x", 17<<10))} {
		if run(open, bytes.NewReader(bad), &bytes.Buffer{}) == nil {
			t.Fatal("bad private key accepted")
		}
	}
	// Even an authentic envelope for a real-shaped recovery record cannot be
	// processed by the drill: fixed binding AND exact synthetic plaintext required.
	index := bytes.Repeat([]byte{1}, 32)
	s, _ := recovery.NewSealer(&key.PublicKey, index)
	for _, binding := range []recovery.Binding{drillBinding, {OrderID: "60000000-0000-4000-8000-000000000002", Stage: "prepared"}} {
		text := []byte("real-shaped recovery content")
		if binding != drillBinding {
			text = []byte("fusion-r1-custody-drill-v1:" + challenge)
		}
		e, err := s.Seal(binding, text)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(envPath, e.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		if run(open, bytes.NewReader(private), &bytes.Buffer{}) == nil {
			t.Fatal("non-drill record accepted")
		}
	}
	if run(append(args, "extra"), nil, &bytes.Buffer{}) == nil {
		t.Fatal("extra argument accepted")
	}
}
