package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/mediaguard"
	"remnawave-fusion/internal/repository"
)

func supportFileValid(f supportdto.FileInput) bool {
	limit := int64(20 << 20)
	switch f.MIME {
	case "video/mp4", "video/quicktime":
		limit = 100 << 20
	case "image/jpeg", "image/png", "image/webp", "application/pdf", "application/zip", "application/x-rar-compressed", "text/plain":
	default:
		return false
	}
	hash, err := hex.DecodeString(f.Hash)
	return err == nil && len(hash) == 32 && hex.EncodeToString(hash) == f.Hash && f.Size > 0 && f.Size <= limit && f.Name != "" && len(f.Name) <= 1024 && utf8.ValidString(f.Name) && !strings.ContainsAny(f.Name, "/\\\x00\r\n")
}
func supportFileActor(p actor.Principal) string {
	if p.Kind == actor.Staff {
		return "admin:" + p.ID
	}
	return "user:" + p.ID
}
func supportFileLock(key, request string) string { return "support:file:" + key + ":" + request }

// Session serialization spans admission, staging, immutable local write and
// attachment commit. Each transaction rechecks current authentication. Failed
// attempts retain their byte charge and durable GC intent; replay charges none.
func (s *SupportStore) SendFile(ctx context.Context, c supportdto.Command, raw supportdto.FileInput, limit int64, prepare func(context.Context) (supportdto.FileInput, error), write func(context.Context, supportdto.File) error) (supportdto.Message, error) {
	var out supportdto.Message
	p, err := s.principal(ctx)
	if err != nil {
		return out, err
	}
	if !supportUUID(c.RequestID) || (c.TicketID != "" && !supportUUID(c.TicketID)) || (p.Kind == actor.Staff && c.TicketID == "") || strings.TrimSpace(c.Text) != c.Text || !utf8.ValidString(c.Text) || utf8.RuneCountInString(c.Text) > 4096 || strings.ContainsRune(c.Text, 0) || !supportFileValid(raw) || prepare == nil || write == nil || limit < 1 {
		return out, ErrSupportConflict
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return out, err
	}
	defer conn.Close()
	key := supportFileActor(p)
	lock := supportFileLock(key, c.RequestID)
	discard := func() { _ = conn.Raw(func(any) error { return driver.ErrBadConn }) }
	if _, err = conn.ExecContext(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, lock); err != nil {
		discard()
		return out, err
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		var released bool
		if e := conn.QueryRowContext(cleanup, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, lock).Scan(&released); e != nil || !released {
			discard()
		}
	}()
	bound := *s
	bound.conn = conn
	payload, _ := json.Marshal(struct {
		Command supportdto.Command
		File    supportdto.FileInput
	}{c, raw})
	sum := sha256.Sum256(payload)
	fingerprint := hex.EncodeToString(sum[:])
	if out, err = bound.admitFile(ctx, p, c, raw.Size, limit, fingerprint); err != nil || out.ID != 0 {
		return out, err
	}
	processed, err := prepare(ctx)
	if err != nil {
		return out, err
	}
	if !supportFileValid(processed) {
		return out, ErrSupportConflict
	}
	tx, owner, err := bound.begin(ctx, p, c.TicketID)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if c.TicketID != "" {
		var open bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM support_tickets WHERE id=$1 AND user_id=$2 AND state='open')`, c.TicketID, owner).Scan(&open); err != nil {
			return out, err
		}
		if !open {
			return out, ErrSupportUnavailable
		}
	}
	f := supportdto.File{ID: uuid.NewString(), Owner: owner, Name: processed.Name, MIME: processed.MIME, Hash: processed.Hash, Size: processed.Size}
	f.Key = "support/" + f.ID
	result, err := tx.ExecContext(ctx, `INSERT INTO files(id,user_id,object_ref,state,size_bytes,content_hash,created_at,original_filename,mime_type,support_actor_key,support_request_key) VALUES($1,$2,$3,'staged',$4,$5,$6,$7,$8,$9,$10)`, f.ID, f.Owner, f.Key, f.Size, f.Hash, s.now().UTC(), f.Name, f.MIME, key, c.RequestID)
	if err != nil {
		return out, err
	}
	if n, e := result.RowsAffected(); e != nil || n != 1 {
		return out, ErrSupportUnavailable
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	if err = write(ctx, f); err != nil {
		return out, err
	}
	return bound.send(ctx, c, f.ID)
}
func (s *SupportStore) admitFile(ctx context.Context, p actor.Principal, c supportdto.Command, size, limit int64, fingerprint string) (supportdto.Message, error) {
	var out supportdto.Message
	tx, _, err := s.begin(ctx, p, c.TicketID)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	key := supportFileActor(p)
	var old string
	err = tx.QueryRowContext(ctx, `SELECT fingerprint FROM support_file_requests WHERE actor_key=$1 AND request_key=$2`, key, c.RequestID).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err == nil && old != fingerprint {
		return out, ErrSupportConflict
	}
	kind := strings.SplitN(key, ":", 2)[0]
	prior, e := scanSupport(tx.QueryRowContext(ctx, `SELECT `+supportColumns+` FROM support_messages WHERE sender_type=$1 AND sender_id=$2 AND request_key=$3`, kind, p.ID, c.RequestID))
	if e == nil {
		if old != fingerprint || prior.FileID == "" || prior.Text != c.Text || (c.TicketID != "" && prior.TicketID != c.TicketID) {
			return out, ErrSupportConflict
		}
		return prior, tx.Commit()
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	now := s.now().UTC()
	if now.IsZero() {
		return out, ErrSupportUnavailable
	}
	if size > limit {
		return out, repository.ErrSupportRate
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO support_ingress_usage(actor_key,day,staff_bytes,window_start,requests) VALUES($1,$2::date,$3,$4,1)
 ON CONFLICT(actor_key,day) DO UPDATE SET staff_bytes=support_ingress_usage.staff_bytes+EXCLUDED.staff_bytes,
 window_start=GREATEST(support_ingress_usage.window_start,EXCLUDED.window_start),
 requests=CASE WHEN support_ingress_usage.window_start<EXCLUDED.window_start THEN 1 ELSE support_ingress_usage.requests+1 END
 WHERE support_ingress_usage.staff_bytes<=$5-$3 AND (support_ingress_usage.window_start<EXCLUDED.window_start OR support_ingress_usage.requests<$6)`, key, now.Format("2006-01-02"), size, now.Truncate(time.Minute), limit, supportdto.RequestsPerMinute)
	if err != nil {
		return out, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return out, err
	}
	if n != 1 {
		return out, repository.ErrSupportRate
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO support_file_requests(actor_key,request_key,fingerprint,created_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, key, c.RequestID, fingerprint, now); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

const supportFileColumns = `f.id,f.user_id,f.object_ref,f.original_filename,f.mime_type,f.content_hash,f.size_bytes`

func scanSupportFile(row interface{ Scan(...any) error }) (supportdto.File, error) {
	var f supportdto.File
	err := row.Scan(&f.ID, &f.Owner, &f.Key, &f.Name, &f.MIME, &f.Hash, &f.Size)
	return f, err
}
func (s *SupportStore) File(ctx context.Context, id string) (supportdto.File, error) {
	var f supportdto.File
	p := actor.FromContext(ctx)
	capability := p.Kind == actor.Worker && p.Channel == actor.Job && p.ID == "support-file-download" && p.AccountID == id
	if !capability {
		var err error
		p, err = s.principal(ctx)
		if err != nil {
			return f, err
		}
	}
	if !supportUUID(id) {
		return f, actor.ErrForbidden
	}
	tx, owner, err := s.begin(ctx, p, "")
	if err != nil {
		return f, err
	}
	defer tx.Rollback()
	if p.Kind == actor.Staff || capability {
		owner = uuid.Nil.String()
	}
	f, err = scanSupportFile(tx.QueryRowContext(ctx, `SELECT `+supportFileColumns+` FROM files f WHERE f.id=$1 AND ($2 OR f.user_id=$3::uuid) AND f.state='attached' AND EXISTS(SELECT 1 FROM support_messages m WHERE m.attachment_id=f.id AND m.user_id=f.user_id)`, id, p.Kind == actor.Staff || capability, owner))
	if errors.Is(err, sql.ErrNoRows) {
		return f, actor.ErrForbidden
	}
	if err != nil {
		return f, err
	}
	if f.Key != "support/"+f.ID {
		return supportdto.File{}, ErrSupportUnavailable
	}
	return f, tx.Commit()
}

// Only canonical worker wiring can request GC. The shared media lease protects
// an exclusive backup snapshot/copy. Try-locking request keys skips active I/O.
func (s *SupportStore) CollectFiles(ctx context.Context, remove func(context.Context, supportdto.File) error) (int, error) {
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != "support-file-gc" || remove == nil {
		return 0, actor.ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	count := 0
	err := mediaguard.WithConnection(ctx, s.db, false, func(ctx context.Context, conn *sql.Conn) error {
		tx, err := conn.BeginTx(context.WithoutCancel(ctx), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var ready bool
		if err = tx.QueryRowContext(ctx, `SELECT NOT recovery_hold AND restore_completed_at IS NOT NULL FROM security_recovery_state WHERE singleton FOR SHARE`).Scan(&ready); err != nil {
			return err
		}
		if !ready {
			return ErrSupportUnavailable
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+supportFileColumns+`,support_actor_key,support_request_key FROM files f WHERE state='staged' AND support_request_key IS NOT NULL AND created_at<=$1 AND NOT EXISTS(SELECT 1 FROM support_messages m WHERE m.attachment_id=f.id) ORDER BY created_at,id LIMIT 100 FOR UPDATE SKIP LOCKED`, s.now().UTC().Add(-15*time.Minute))
		if err != nil {
			return err
		}
		type pending struct {
			f            supportdto.File
			key, request string
		}
		list := []pending{}
		for rows.Next() {
			var v pending
			if err = rows.Scan(&v.f.ID, &v.f.Owner, &v.f.Key, &v.f.Name, &v.f.MIME, &v.f.Hash, &v.f.Size, &v.key, &v.request); err != nil {
				rows.Close()
				return err
			}
			list = append(list, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, v := range list {
			var locked bool
			if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`, supportFileLock(v.key, v.request)).Scan(&locked); err != nil {
				return err
			}
			if !locked {
				continue
			}
			if v.f.Key != "support/"+v.f.ID {
				return ErrSupportUnavailable
			}
			if err = remove(ctx, v.f); err != nil {
				return err
			}
			r, e := tx.ExecContext(ctx, `DELETE FROM files WHERE id=$1 AND state='staged'`, v.f.ID)
			if e != nil {
				return e
			}
			n, e := r.RowsAffected()
			if e != nil || n != 1 {
				return ErrSupportUnavailable
			}
			count++
		}
		return tx.Commit()
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}
