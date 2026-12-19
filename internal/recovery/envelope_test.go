package recovery

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"github.com/stretchr/testify/require"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func keyFixture(t *testing.T) (*rsa.PrivateKey, *Sealer) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	mac := make([]byte, 32)
	_, err = rand.Read(mac)
	require.NoError(t, err)
	sealer, err := NewSealer(&key.PublicKey, mac)
	require.NoError(t, err)
	return key, sealer
}
func bindingFixture() Binding {
	return Binding{OrderID: "60000000-0000-4000-8000-000000000001", Stage: "prepared"}
}
func TestRecoveryEnvelopeRoundTripAndBinding(t *testing.T) {
	key, sealer := keyFixture(t)
	input := []byte(`{"schema_version":1,"verified_email":"private@example.test","prepared":true}`)
	first, err := sealer.Seal(bindingFixture(), input)
	require.NoError(t, err)
	second, err := sealer.Seal(bindingFixture(), input)
	require.NoError(t, err)
	require.Equal(t, first.LogicalHash(), second.LogicalHash())
	require.NotEqual(t, digest(input), first.LogicalHash(), "plaintext digest must not be exposed outside ciphertext")
	otherBinding := bindingFixture()
	otherBinding.OrderID = "60000000-0000-4000-8000-000000000002"
	other, err := sealer.Seal(otherBinding, input)
	require.NoError(t, err)
	require.NotEqual(t, first.LogicalHash(), other.LogicalHash())
	require.NotEqual(t, first.CipherHash(), second.CipherHash())
	require.NotContains(t, string(first.Bytes()), "private@example.test")
	decoded, err := DecodeEnvelope(first.Bytes())
	require.NoError(t, err)
	plain, err := OpenUnverified(key, decoded)
	require.NoError(t, err)
	require.Equal(t, input, plain)
	altered := decoded
	altered.wire.OrderID = "60000000-0000-4000-8000-000000000002"
	_, err = OpenUnverified(key, altered)
	require.ErrorIs(t, err, ErrDecrypt)
	altered = decoded
	altered.wire.Payload = append([]byte(nil), decoded.wire.Payload...)
	altered.wire.Payload[0] ^= 1
	_, err = OpenUnverified(key, altered)
	require.ErrorIs(t, err, ErrDecrypt)
	_, err = DecodeEnvelope(bytes.Replace(first.Bytes(), []byte(`"version":1`), []byte(`"version":1,"version":1`), 1))
	require.ErrorIs(t, err, ErrInvalid)
	_, err = DecodeEnvelope(append(first.Bytes(), []byte(`{}`)...))
	require.ErrorIs(t, err, ErrInvalid)
}
func TestRecoverySealerRejectsInvalidInputsAndCopiesKey(t *testing.T) {
	key, sealer := keyFixture(t)
	public := rsa.PublicKey{N: new(big.Int).Set(key.N), E: key.E}
	copySealer, err := NewSealer(&public, sealer.indexKey[:])
	require.NoError(t, err)
	public.N.SetInt64(3)
	sealed, err := copySealer.Seal(bindingFixture(), []byte("context"))
	require.NoError(t, err)
	_, err = OpenUnverified(key, sealed)
	require.NoError(t, err)
	_, err = NewSealer(&key.PublicKey, nil)
	require.ErrorIs(t, err, ErrInvalid)
	require.Equal(t, "[private recovery sealer]", fmt.Sprintf("%#v", *sealer))
	_, err = NewSealer(&public, sealer.indexKey[:])
	require.ErrorIs(t, err, ErrInvalid)
	bad := bindingFixture()
	bad.OrderID = "../escape"
	_, err = sealer.Seal(bad, []byte("x"))
	require.ErrorIs(t, err, ErrInvalid)
	_, err = sealer.Seal(bindingFixture(), make([]byte, MaxPlaintext+1))
	require.ErrorIs(t, err, ErrInvalid)
	sealer.random = &failingRandom{}
	_, err = sealer.Seal(bindingFixture(), []byte("x"))
	require.Error(t, err)
}

type failingRandom struct{}

func (*failingRandom) Read([]byte) (int, error) { return 0, errors.New("synthetic RNG unavailable") }
func TestRecoveryLocalStorePrivateWriteOnceAndConcurrentReplay(t *testing.T) {
	_, sealer := keyFixture(t)
	root := filepath.Join(t.TempDir(), "vault")
	store, err := NewLocalStore(root)
	require.NoError(t, err)
	defer store.Close()
	facts, err := store.Facts(context.Background())
	require.NoError(t, err)
	require.True(t, facts.Private)
	require.True(t, facts.WriteOnce)
	require.False(t, facts.OffNode)
	first, err := sealer.Seal(bindingFixture(), []byte("private verified mapping fixture"))
	require.NoError(t, err)
	var wg sync.WaitGroup
	results := make(chan Stored, 4)
	failures := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, err := sealer.Seal(bindingFixture(), []byte("private verified mapping fixture"))
			if err != nil {
				failures <- err
				return
			}
			m, err := store.PutIfAbsent(context.Background(), e)
			if err != nil {
				failures <- err
				return
			}
			results <- m
		}()
	}
	wg.Wait()
	close(failures)
	close(results)
	for err := range failures {
		require.NoError(t, err)
	}
	created := 0
	cipherHash := ""
	for m := range results {
		if m.Created {
			created++
		}
		if cipherHash == "" {
			cipherHash = m.CipherHash
		}
		require.Equal(t, cipherHash, m.CipherHash)
	}
	require.Equal(t, 1, created)
	changed, err := sealer.Seal(bindingFixture(), []byte("different mapping fixture"))
	require.NoError(t, err)
	_, err = store.PutIfAbsent(context.Background(), changed)
	require.ErrorIs(t, err, ErrConflict)
	m, err := store.Head(context.Background(), bindingFixture())
	require.NoError(t, err)
	require.Equal(t, first.LogicalHash(), m.LogicalHash)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	raw, err := os.ReadFile(filepath.Join(root, entries[0].Name()))
	require.NoError(t, err)
	require.False(t, strings.Contains(string(raw), "private verified mapping fixture"))
	info, err := entries[0].Info()
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	outside := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	require.NoError(t, os.Symlink(outside, link))
	_, err = NewLocalStore(link)
	require.ErrorIs(t, err, ErrPermissions)
}
