// Offline custody drill only. Never called by the application; no network,
// database, key generation, recovery import or live index-key rotation.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"remnawave-fusion/internal/recovery"
)

var invalid = errors.New("custody drill failed: invalid input, key or envelope")
var drillBinding = recovery.Binding{OrderID: "60000000-0000-4000-8000-000000000001", Stage: "prepared"}

func bounded(r io.Reader, max int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil || len(raw) == 0 || int64(len(raw)) > max {
		return nil, invalid
	}
	return raw, nil
}
func readFile(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, invalid
	}
	return bounded(f, max)
}
func sum(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func run(args []string, private io.Reader, out io.Writer) error {
	if len(args) == 0 || (args[0] != "seal" && args[0] != "open") {
		return invalid
	}
	f := flag.NewFlagSet("recovery-custody", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	pubPath := f.String("public-key", "", "public PKIX PEM (seal only)")
	keyID := f.String("key-id", "", "independently confirmed PKIX DER SHA256")
	challenge := f.String("challenge", "", "fresh owner-generated 32-byte hex challenge")
	envPath := f.String("envelope", "", "synthetic envelope file (open only)")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return invalid
	}
	rawChallenge, err := hex.DecodeString(*challenge)
	if err != nil || len(rawChallenge) != 32 || hex.EncodeToString(rawChallenge) != *challenge {
		return invalid
	}
	plain := []byte("fusion-r1-custody-drill-v1:" + *challenge)
	defer clear(plain)
	if args[0] == "seal" {
		if *pubPath == "" || *envPath != "" {
			return invalid
		}
		raw, err := readFile(*pubPath, 16<<10)
		if err != nil {
			return invalid
		}
		pub, err := recovery.RuntimePublicKey(raw, *keyID)
		if err != nil {
			return invalid
		}
		// This random index belongs ONLY to the synthetic drill, never runtime state.
		index := make([]byte, 32)
		defer clear(index)
		if _, err = io.ReadFull(rand.Reader, index); err != nil {
			return invalid
		}
		s, err := recovery.NewSealer(pub, index)
		if err != nil {
			return invalid
		}
		e, err := s.Seal(drillBinding, plain)
		if err != nil {
			return invalid
		}
		_, err = out.Write(e.Bytes())
		return err
	}
	if *envPath == "" || *pubPath != "" {
		return invalid
	}
	raw, err := readFile(*envPath, recovery.MaxEnvelope)
	if err != nil {
		return invalid
	}
	e, err := recovery.DecodeEnvelope(raw)
	if err != nil || e.Binding() != drillBinding || e.KeyID() != *keyID {
		return invalid
	}
	rawKey, err := bounded(private, 16<<10)
	if err != nil {
		return invalid
	}
	defer clear(rawKey)
	trimmed := bytes.TrimSpace(rawKey)
	if !bytes.HasPrefix(trimmed, []byte("-----BEGIN PRIVATE KEY-----")) {
		return invalid
	}
	block, rest := pem.Decode(trimmed)
	if block == nil || block.Type != "PRIVATE KEY" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return invalid
	}
	defer clear(block.Bytes)
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return invalid
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok || key.Validate() != nil {
		return invalid
	}
	opened, err := recovery.OpenUnverified(key, e)
	if err != nil {
		return invalid
	}
	defer clear(opened)
	if !bytes.Equal(opened, plain) {
		return invalid
	}
	return json.NewEncoder(out).Encode(struct {
		Status        string `json:"status"`
		KeyID         string `json:"key_id"`
		EnvelopeHash  string `json:"envelope_sha256"`
		ChallengeHash string `json:"challenge_sha256"`
	}{"PASS_SYNTHETIC_DECRYPT_ONLY", *keyID, sum(raw), sum(rawChallenge)})
}
func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, invalid)
		os.Exit(1)
	}
}
