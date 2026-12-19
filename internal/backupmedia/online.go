package backupmedia

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"remnawave-fusion/internal/storage"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const OnlineMarker = "FUSION_BACKUP_ONLINE_GC_V1"
const DumpComplete = "FUSION_PG_DUMP_COMPLETE_V1\n"

type OnlineHeader struct {
	Format        string    `json:"format"`
	SnapshotID    string    `json:"snapshot_id"`
	SnapshotAtUTC time.Time `json:"snapshot_at_utc"`
	MediaObjects  int       `json:"media_objects"`
}

// NamespacedStore maps a single archive's local/... entries to their
// distinct storage roots. Legacy unnamespaced V1 archives cannot be restored
// through this adapter. Restore still validates all bytes before any writes.
type NamespacedStore map[string]Store

func (s NamespacedStore) resolve(key string) (Store, string, error) {
	backend, original, ok := strings.Cut(key, "/")
	if !ok || !validKey(original) || backend != "local" || s[backend] == nil {
		return nil, "", errors.New("snapshot media backend is unavailable")
	}
	return s[backend], original, nil
}
func (s NamespacedStore) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	store, key, err := s.resolve(key)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, key)
}
func (s NamespacedStore) Put(ctx context.Context, obj Object, input io.Reader) error {
	store, key, err := s.resolve(obj.Key)
	if err != nil {
		return err
	}
	obj.Key = key
	return store.Put(ctx, obj, input)
}

type localStore struct{ local *storage.LocalStorage }

func (s localStore) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.local.Open(ctx, key)
}
func (s localStore) Put(ctx context.Context, obj Object, input io.Reader) error {
	_, err := s.local.UploadFile(ctx, obj.Key, input, obj.Size, obj.MIME)
	return err
}

// ExportOnline writes one JSON header line, waits for the exact native dump
// completion ACK, then streams one V1 tar with explicit backend namespaces.
// The lease/exporter stays open through both stages. Only a successful process
// exit makes the stream eligible for a host manifest; a header/partial tar alone
// is never completion. The host must bound and cancel its pipes as well.
func ExportOnline(ctx context.Context, db *sql.DB, stores NamespacedStore, ack io.ReadCloser, out io.WriteCloser) error {
	if ack == nil || out == nil {
		return errors.New("online snapshot requires input and output")
	}
	if ctx == nil {
		return errors.New("online snapshot context is required")
	}
	// Bound stalled ACK/output pipes as well as SQL. No detached reader goroutine.
	stop := context.AfterFunc(ctx, func() { _ = ack.Close(); _ = out.Close() })
	defer stop()
	return WithProtectedSnapshot(ctx, db, func(ctx context.Context, tx *sql.Tx, snapshot ExportedSnapshot) error {
		refs, err := SnapshotMediaObjects(ctx, tx)
		if err != nil {
			return err
		}
		objects := []Object{}
		for _, backend := range []string{"local"} {
			for _, obj := range refs[backend] {
				obj.Key = backend + "/" + obj.Key
				if _, _, err = stores.resolve(obj.Key); err != nil {
					return err
				}
				objects = append(objects, obj)
			}
		}
		header := OnlineHeader{Format: OnlineMarker, SnapshotID: snapshot.ID, SnapshotAtUTC: snapshot.TransactionStartedAtUTC, MediaObjects: len(objects)}
		if err = json.NewEncoder(out).Encode(header); err != nil {
			return err
		}
		token := make([]byte, len(DumpComplete))
		if _, err = io.ReadFull(ack, token); err != nil {
			return errors.New("native snapshot dump did not acknowledge completion")
		}
		if string(token) != DumpComplete {
			return errors.New("invalid native dump acknowledgement")
		}
		if _, err = ExportIndexed(ctx, objects, stores, out); err != nil {
			return err
		}
		return nil
	})
}

func runOnline(seconds string, input io.ReadCloser, out io.WriteCloser) error {
	duration, err := strconv.Atoi(seconds)
	if err != nil || duration <= 0 || duration > 21600 {
		return errors.New("online backup needs an explicit timeout of 1..21600 seconds")
	}
	if os.Getenv("DATABASE_URL") == "" {
		return errors.New("online backup database configuration is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(duration)*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		return errors.New("online backup database configuration is invalid")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	// Runtime's immutable uploads root; no application/bootstrap is started.
	local, err := storage.NewLocalStorage("data/uploads")
	if err != nil {
		return errors.New("local backup storage is unavailable")
	}
	stores := NamespacedStore{"local": localStore{local}}
	// Inherited Docker exec stdin/stdout can be blocking descriptors that Close
	// cannot interrupt. Duplicate them in nonblocking mode so os.NewFile enrolls
	// pipes in Go's poller; context-driven Close then unblocks reads/writes.
	if file, ok := input.(*os.File); ok {
		pipe, err := pollableBackupFile(file)
		if err != nil {
			return err
		}
		defer pipe.Close()
		input = pipe
	}
	if file, ok := out.(*os.File); ok {
		pipe, err := pollableBackupFile(file)
		if err != nil {
			return err
		}
		defer pipe.Close()
		out = pipe
	}
	return ExportOnline(ctx, db, stores, input, out)
}

func pollableBackupFile(file *os.File) (*os.File, error) {
	fd, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		return nil, err
	}
	if err = syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	pipe := os.NewFile(uintptr(fd), "fusion-backup-pipe")
	if pipe == nil {
		syscall.Close(fd)
		return nil, errors.New("cannot prepare bounded backup pipe")
	}
	return pipe, nil
}
