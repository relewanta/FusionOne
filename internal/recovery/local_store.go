package recovery

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"io"
	"os"
)

var ErrConflict = errors.New("vault_conflict")
var ErrPermissions = errors.New("vault_permissions")
var ErrUnconfirmed = errors.New("vault_unconfirmed")

type StoreFacts struct {
	Private, WriteOnce, OffNode bool
	EvidenceRef                 string
	DataPolicyRef               string
}
type Stored struct {
	Binding                        Binding
	KeyID, LogicalHash, CipherHash string
	Created                        bool
}

// LocalStore is a private/write-once DEVELOPMENT backend. OffNode is always
// false; it MUST NOT qualify a production before-provider-create vault gate.
// There is deliberately no final-object overwrite/delete operation.
type LocalStore struct{ root *os.Root }

func NewLocalStore(path string) (*LocalStore, error) {
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, ErrPermissions
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return &LocalStore{root}, nil
}
func (s *LocalStore) Close() error { return s.root.Close() }
func (s *LocalStore) Facts(context.Context) (StoreFacts, error) {
	return StoreFacts{Private: true, WriteOnce: true, OffNode: false, EvidenceRef: "local-filesystem-only"}, nil
}
func objectName(b Binding) (string, error) {
	if !b.valid() {
		return "", ErrInvalid
	}
	return b.OrderID + "." + b.Stage + "." + b.AttemptID + ".sealed", nil
}
func (s *LocalStore) read(ctx context.Context, b Binding) (Envelope, error) {
	if err := ctx.Err(); err != nil {
		return Envelope{}, err
	}
	name, err := objectName(b)
	if err != nil {
		return Envelope{}, err
	}
	f, err := s.root.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return Envelope{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > MaxEnvelope {
		return Envelope{}, ErrPermissions
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxEnvelope+1))
	if err != nil {
		return Envelope{}, err
	}
	record, err := DecodeEnvelope(raw)
	if err != nil {
		return Envelope{}, err
	}
	if record.Binding() != b {
		return Envelope{}, ErrConflict
	}
	return record, nil
}
func metadata(e Envelope, created bool) Stored {
	return Stored{Binding: e.Binding(), KeyID: e.KeyID(), LogicalHash: e.LogicalHash(), CipherHash: e.CipherHash(), Created: created}
}
func (s *LocalStore) Head(ctx context.Context, b Binding) (Stored, error) {
	e, err := s.read(ctx, b)
	if err != nil {
		return Stored{}, err
	}
	return metadata(e, false), nil
}
func (s *LocalStore) syncDir() error {
	f, err := s.root.OpenFile(".", os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func (s *LocalStore) PutIfAbsent(ctx context.Context, e Envelope) (Stored, error) {
	if err := ctx.Err(); err != nil {
		return Stored{}, err
	}
	if !e.valid() {
		return Stored{}, ErrInvalid
	}
	name, err := objectName(e.Binding())
	if err != nil {
		return Stored{}, err
	}
	temporary := ".capsule-" + uuid.NewString()
	f, err := s.root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Stored{}, err
	}
	defer s.root.Remove(temporary)
	raw := e.Bytes()
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return Stored{}, err
	}
	if closeErr != nil {
		return Stored{}, closeErr
	}
	if err = ctx.Err(); err != nil {
		return Stored{}, err
	}
	err = s.root.Link(temporary, name)
	if errors.Is(err, os.ErrExist) {
		previous, err := s.read(ctx, e.Binding())
		if err != nil {
			return Stored{}, err
		}
		if previous.KeyID() != e.KeyID() || previous.LogicalHash() != e.LogicalHash() {
			return Stored{}, ErrConflict
		}
		if err = s.syncDir(); err != nil {
			return Stored{}, ErrUnconfirmed
		}
		return metadata(previous, false), nil
	}
	if err != nil {
		return Stored{}, err
	}
	if err = s.syncDir(); err != nil {
		return Stored{}, ErrUnconfirmed
	}
	return metadata(e, true), nil
}
