// Package backupmedia implements the offline storage helper. It never starts the application.
package backupmedia

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"remnawave-fusion/internal/storage"
	"strings"
	"time"
)

const Marker = "FUSION_BACKUP_MEDIA_V1"
const indexName = "MEDIA-INDEX.json"

type Object struct {
	Key    string `json:"key"`
	Size   int64  `json:"size"`
	MIME   string `json:"mime"`
	SHA256 string `json:"sha256"`
}
type Store interface {
	Open(context.Context, string) (io.ReadCloser, error)
	Put(context.Context, Object, io.Reader) error
}

func validKey(key string) bool {
	return fs.ValidPath(key) && key != "." && !strings.ContainsRune(key, '\\')
}

// Export includes only objects referenced by the snapshot database, not unrelated bucket data.
func Export(ctx context.Context, objects []Object, store Store, out io.Writer) error {
	_, err := ExportIndexed(ctx, objects, store, out)
	return err
}

// ExportIndexed preserves the V1 archive format and returns its byte-verified
// immutable object index only after successful completion of the entire stream.
func ExportIndexed(ctx context.Context, objects []Object, store Store, out io.Writer) ([]Object, error) {
	writer := tar.NewWriter(out)
	seen := map[string]Object{}
	index := []Object{}
	for _, object := range objects {
		if !validKey(object.Key) || object.Size < 0 || object.Size == math.MaxInt64 {
			return nil, errors.New("invalid media metadata")
		}
		if previous, ok := seen[object.Key]; ok {
			if previous.Size != object.Size || previous.MIME != object.MIME || previous.SHA256 != object.SHA256 {
				return nil, errors.New("conflicting object references")
			}
			continue
		}
		seen[object.Key] = object
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if store == nil {
			return nil, errors.New("media objects exist but storage is not configured")
		}
		input, err := store.Open(ctx, object.Key)
		if err != nil {
			return nil, fmt.Errorf("read media object: %w", err)
		}
		if err = writer.WriteHeader(&tar.Header{Name: "objects/" + object.Key, Mode: 0600, Size: object.Size, Typeflag: tar.TypeReg}); err != nil {
			input.Close()
			return nil, err
		}
		sum := sha256.New()
		count, copyErr := io.Copy(io.MultiWriter(writer, sum), io.LimitReader(input, object.Size+1))
		closeErr := input.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if count != object.Size {
			return nil, errors.New("media size does not match database")
		}
		digest := hex.EncodeToString(sum.Sum(nil))
		if object.SHA256 != "" && object.SHA256 != digest {
			return nil, errors.New("object checksum differs from expected manifest")
		}
		object.SHA256 = digest
		index = append(index, object)
	}
	raw, err := json.Marshal(index)
	if err != nil {
		return nil, err
	}
	if len(raw) > 16<<20 {
		return nil, errors.New("media backup index exceeds the supported size")
	}
	if err = writer.WriteHeader(&tar.Header{Name: indexName, Mode: 0600, Size: int64(len(raw)), Typeflag: tar.TypeReg}); err != nil {
		return nil, err
	}
	if _, err = writer.Write(raw); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return index, nil
}

// Inspect reads and hashes the entire stream before any restore writes are allowed.
func Inspect(input io.Reader) ([]Object, error) {
	reader := tar.NewReader(input)
	actual := map[string]Object{}
	var index []Object
	indexSeen := false
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag != tar.TypeReg || header.Size < 0 {
			return nil, errors.New("invalid media archive member")
		}
		if header.Name == indexName {
			if indexSeen || header.Size > 16<<20 {
				return nil, errors.New("invalid media index")
			}
			indexSeen = true
			if err = json.NewDecoder(io.LimitReader(reader, 16<<20)).Decode(&index); err != nil {
				return nil, err
			}
			continue
		}
		if indexSeen || !strings.HasPrefix(header.Name, "objects/") {
			return nil, errors.New("invalid media archive layout")
		}
		key := strings.TrimPrefix(header.Name, "objects/")
		if !validKey(key) {
			return nil, errors.New("invalid media object key")
		}
		if _, exists := actual[key]; exists {
			return nil, errors.New("duplicate media object")
		}
		hash := sha256.New()
		count, err := io.Copy(hash, reader)
		if err != nil {
			return nil, err
		}
		actual[key] = Object{Key: key, Size: count, SHA256: hex.EncodeToString(hash.Sum(nil))}
	}
	if !indexSeen || len(actual) != len(index) {
		return nil, errors.New("incomplete media archive")
	}
	seen := map[string]bool{}
	for _, object := range index {
		saved, exists := actual[object.Key]
		if seen[object.Key] || !exists || saved.Size != object.Size || saved.SHA256 != object.SHA256 {
			return nil, errors.New("media archive checksum mismatch")
		}
		seen[object.Key] = true
	}
	return index, nil
}

func Restore(ctx context.Context, input io.ReadSeeker, store Store) error {
	objects, err := Inspect(input)
	if err != nil {
		return err
	}
	if len(objects) == 0 {
		return nil
	}
	if store == nil {
		return errors.New("media restore is not configured")
	}
	byKey := map[string]Object{}
	for _, object := range objects {
		byKey[object.Key] = object
	}
	// Do not overwrite a destination's object with different content.
	for _, object := range objects {
		existing, err := store.Open(ctx, object.Key)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("check media destination: %w", err)
			}
			continue
		}
		sum := sha256.New()
		count, copyErr := io.Copy(sum, existing)
		existing.Close()
		if copyErr != nil {
			return copyErr
		}
		if count != object.Size || hex.EncodeToString(sum.Sum(nil)) != object.SHA256 {
			return errors.New("media destination contains conflicting objects; use a separate empty directory")
		}
		delete(byKey, object.Key)
	}
	if _, err = input.Seek(0, io.SeekStart); err != nil {
		return err
	}
	reader := tar.NewReader(input)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		object, needed := byKey[strings.TrimPrefix(header.Name, "objects/")]
		if !needed || header.Name == indexName {
			continue
		}
		if err = store.Put(ctx, object, reader); err != nil {
			return err
		}
	}
}

// SnapshotObjects excludes unfinished writes: their journal rows can exist
// before any object does. Ready/attached objects (including backup holds) remain
// part of the offline snapshot; restore can safely GC an unfinished journal.
type snapshotQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// A transaction keeps reference enumeration on the same view as pg_dump.
// The existing offline caller can continue using its paused database connection.
func SnapshotObjects(ctx context.Context, db snapshotQueryer) ([]Object, error) {
	rows, err := db.QueryContext(ctx, "SELECT storage_key,mime_type,size FROM files WHERE storage_backend IN ('local','') AND support_state<>'staged' UNION ALL SELECT storage_key,mime_type,size FROM guide_images WHERE storage_backend IN ('local','') AND purged_at IS NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	objects := []Object{}
	for rows.Next() {
		var object Object
		if err = rows.Scan(&object.Key, &object.MIME, &object.Size); err != nil {
			return nil, err
		}
		objects = append(objects, object)
	}
	return objects, rows.Err()
}

func Run(args []string) error {
	if len(args) == 1 && args[0] == "online-probe" {
		_, err := fmt.Fprintln(os.Stdout, OnlineMarker)
		return err
	}
	if len(args) == 2 && args[0] == "online-export" {
		return runOnline(args[1], os.Stdin, os.Stdout)
	}

	if len(args) == 1 && args[0] == "probe-db" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
		if err != nil {
			return errors.New("database configuration is invalid")
		}
		defer db.Close()
		if err = db.PingContext(ctx); err != nil {
			return errors.New("restored runtime database connection failed")
		}
		return nil
	}
	if len(args) == 1 && args[0] == "probe" {
		_, err := fmt.Fprintln(os.Stdout, Marker)
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	if len(args) == 1 && args[0] == "export" {
		db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
		if err != nil {
			return errors.New("backup database configuration is invalid")
		}
		defer db.Close()
		objects, err := SnapshotObjects(ctx, db)
		if err != nil {
			return errors.New("cannot read media references from database")
		}

		if len(objects) == 0 {
			return Export(ctx, objects, nil, os.Stdout)
		}
		local, err := storage.NewLocalStorage("data/uploads")
		if err != nil {
			return err
		}
		return Export(ctx, objects, localStore{local}, os.Stdout)
	}
	if len(args) == 2 && args[0] == "restore" {
		input, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer input.Close()
		objects, err := Inspect(input)
		if err != nil {
			return err
		}
		if len(objects) == 0 {
			return nil
		}
		local, err := storage.NewLocalStorage("data/uploads")
		if err != nil {
			return err
		}
		if _, err = input.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return Restore(ctx, input, localStore{local})
	}
	return errors.New("use backup-storage export or backup-storage restore /path/to/media.tar")
}
