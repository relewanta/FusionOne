package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/domain/actor"
)

var ErrSupportTemplateInput = errors.New("invalid support template")

func templateRevision(t supportdto.Template, stamp int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s\x00%s", t.ID, t.Title, t.Text, t.CreatedAt.UTC().Format(time.RFC3339Nano))))
	return fmt.Sprintf("%d:%x", stamp, sum)
}
func scanTemplate(row interface{ Scan(...any) error }) (supportdto.Template, error) {
	var t supportdto.Template
	var stamp int64
	err := row.Scan(&t.ID, &t.Title, &t.Text, &t.CreatedAt, &stamp)
	if err == nil {
		t.Revision = templateRevision(t, stamp)
	}
	return t, err
}
func (s *SupportStore) templateTx(ctx context.Context, write bool) (*sql.Tx, error) {
	p, err := s.principal(ctx)
	if err != nil || p.Kind != actor.Staff || (write && p.Authorize(actor.Owner, "") != nil) {
		return nil, actor.ErrForbidden
	}
	tx, _, err := s.begin(ctx, p, "")
	return tx, err
}

const templateColumns = `id,title,text,created_at,owner_revision`

func (s *SupportStore) Templates(ctx context.Context) ([]supportdto.Template, error) {
	tx, err := s.templateTx(ctx, false)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT `+templateColumns+` FROM support_templates ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	list := []supportdto.Template{}
	for rows.Next() {
		t, e := scanTemplate(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		list = append(list, t)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return list, tx.Commit()
}
func (s *SupportStore) templateAudit(ctx context.Context, tx *sql.Tx, t supportdto.Template, action string) error {
	now := s.now().UTC()
	if now.IsZero() {
		return ErrSupportUnavailable
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'owner_support_template',$3,jsonb_build_object('template_id',$4::integer,'revision',$5::text,'changed_fields',jsonb_build_array('title','text')),$6)`, uuid.NewString(), actor.FromContext(ctx).ID, action, t.ID, t.Revision, now)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrSupportUnavailable
	}
	return nil
}
func (s *SupportStore) CreateTemplate(ctx context.Context, title, text string) error {
	p, err := s.principal(ctx)
	if err != nil || p.Authorize(actor.Owner, "") != nil {
		return actor.ErrForbidden
	}
	if strings.TrimSpace(title) == "" || strings.TrimSpace(text) == "" || !utf8.ValidString(title) || !utf8.ValidString(text) || utf8.RuneCountInString(title) > 100 || utf8.RuneCountInString(text) > 4096 || strings.ContainsRune(title, 0) || strings.ContainsRune(text, 0) {
		return ErrSupportTemplateInput
	}
	tx, err := s.templateTx(ctx, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := scanTemplate(tx.QueryRowContext(ctx, `INSERT INTO support_templates(title,text,created_at) VALUES($1,$2,$3) RETURNING `+templateColumns, title, text, s.now().UTC()))
	if err != nil {
		return err
	}
	if err = s.templateAudit(ctx, tx, t, "support_template_created"); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *SupportStore) DeleteTemplate(ctx context.Context, id int, revision string) error {
	tx, err := s.templateTx(ctx, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if id < 1 || len(revision) > 128 || strings.TrimSpace(revision) == "" {
		return ErrSupportTemplateInput
	}
	t, err := scanTemplate(tx.QueryRowContext(ctx, `SELECT `+templateColumns+` FROM support_templates WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return err
	}
	if revision != t.Revision {
		return ErrSupportConflict
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM support_templates WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrSupportUnavailable
	}
	if err = s.templateAudit(ctx, tx, t, "support_template_deleted"); err != nil {
		return err
	}
	return tx.Commit()
}
