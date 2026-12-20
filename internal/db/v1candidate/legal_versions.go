package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"remnawave-fusion/internal/domain/actor"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrLegalRevision = errors.New("approved_legal_revision_required")

// Public facts supplied/approved by the actual seller. No tax/refund promises,
// processing deadlines, receipts or third-party provider capability are invented.
type LegalSeller struct {
	Name                string `json:"name"`
	Form                string `json:"form"`
	Contact             string `json:"contact"`
	SettlementProcess   string `json:"settlement_process"`
	ManualRefundProcess string `json:"manual_refund_process"`
	ApprovalRef         string `json:"approval_ref"`
}
type LegalBundle struct {
	Seller  LegalSeller `json:"seller"`
	Terms   string      `json:"terms"`
	Rules   string      `json:"rules"`
	Privacy string      `json:"privacy"`
}
type LegalPublication struct {
	Version     string            `json:"version"`
	Revision    int64             `json:"revision"`
	URLs        map[string]string `json:"urls"`
	PublishedAt time.Time         `json:"published_at"`
}
type LegalRevisionSummary struct {
	Version     string            `json:"version"`
	URLs        map[string]string `json:"urls"`
	PublishedAt time.Time         `json:"published_at"`
	Current     bool              `json:"current"`
	Seller      LegalSeller       `json:"seller"`
}
type LegalPublishCommand struct {
	ID, Reason       string
	ExpectedRevision int64
}
type LegalPublicationAuthority interface {
	// Verify current owner session and real seller/process/content approval using
	// existing evidence locally. No remote call or financial operation in this tx.
	AuthorizeLegalPublication(context.Context, *sql.Tx, actor.Principal, LegalBundle) error
}
type LegalArchive struct {
	db        *sql.DB
	now       func() time.Time
	authority LegalPublicationAuthority
}

func NewLegalArchive(ctx context.Context, db *sql.DB, now func() time.Time, authority LegalPublicationAuthority) (*LegalArchive, error) {
	if db == nil || now == nil || authority == nil {
		return nil, ErrLegalRevision
	}
	if err := Verify(ctx, db, Fingerprint()); err != nil {
		return nil, err
	}
	return &LegalArchive{db, now, authority}, nil
}
func legalDigest(data []byte) string { v := sha256.Sum256(data); return hex.EncodeToString(v[:]) }
func freezeLegal(b LegalBundle) (string, map[string]string, []byte, error) {
	if b.Seller.Form != "self_employed" || !safeEvidenceRef.MatchString(b.Seller.ApprovalRef) {
		return "", nil, nil, ErrLegalRevision
	}
	for _, s := range []string{b.Seller.Name, b.Seller.Contact, b.Seller.SettlementProcess, b.Seller.ManualRefundProcess} {
		if strings.TrimSpace(s) == "" || !utf8.ValidString(s) || len(s) > 4096 {
			return "", nil, nil, ErrLegalRevision
		}
	}
	hashes := map[string]string{}
	total := 0
	for kind, s := range map[string]string{"terms": b.Terms, "rules": b.Rules, "privacy": b.Privacy} {
		if strings.TrimSpace(s) == "" || !utf8.ValidString(s) || len(s) > 256*1024 {
			return "", nil, nil, ErrLegalRevision
		}
		total += len(s)
		hashes[kind] = legalDigest([]byte(s))
	}
	if total > 512*1024 {
		return "", nil, nil, ErrLegalRevision
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return "", nil, nil, err
	}
	return legalDigest(raw), hashes, raw, nil
}
func legalPublication(version string, revision int64, publishedAt time.Time) LegalPublication {
	urls := map[string]string{}
	for _, kind := range []string{"terms", "rules", "privacy"} {
		urls[kind] = "/api/public/legal/" + version + "/" + kind
	}
	return LegalPublication{Version: version, Revision: revision, URLs: urls, PublishedAt: publishedAt.UTC()}
}
func (s *LegalArchive) Publish(ctx context.Context, c LegalPublishCommand, b LegalBundle) (LegalPublication, error) {
	var out LegalPublication
	p := actor.FromContext(ctx)
	if p.Authorize(actor.Owner, "") != nil {
		return out, actor.ErrForbidden
	}
	if !validCatalogID(c.ID) || c.ExpectedRevision < 0 || !safeEvidenceRef.MatchString(c.Reason) {
		return out, ErrLegalRevision
	}
	version, hashes, raw, err := freezeLegal(b)
	if err != nil {
		return out, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion:inbound-policy',0))`); err != nil {
		return out, err
	}
	if err = s.authority.AuthorizeLegalPublication(ctx, tx, p, b); err != nil {
		return out, err
	}
	var old []byte
	var by, reason, action string
	err = tx.QueryRowContext(ctx, `SELECT actor,reason,action,safe_diff FROM admin_audit WHERE id=$1`, c.ID).Scan(&by, &reason, &action, &old)
	if err == nil {
		var previous struct {
			Version  string `json:"version"`
			Expected int64  `json:"expected_revision"`
			Revision int64  `json:"revision"`
		}
		if json.Unmarshal(old, &previous) != nil || previous.Version != version || previous.Expected != c.ExpectedRevision || by != p.ID || reason != c.Reason || action != "legal_published" {
			return out, ErrLegalRevision
		}
		var publishedAt time.Time
		if err = tx.QueryRowContext(ctx, `SELECT created_at FROM legal_revisions WHERE version=$1`, version).Scan(&publishedAt); err != nil {
			return out, err
		}
		return legalPublication(version, previous.Revision, publishedAt), tx.Commit()
	}
	if err != sql.ErrNoRows {
		return out, err
	}
	at := s.now().Round(0).UTC()
	if at.IsZero() || at.Nanosecond()%1000 != 0 {
		return out, ErrLegalRevision
	}
	hashJSON, _ := json.Marshal(hashes)
	_, err = tx.ExecContext(ctx, `INSERT INTO legal_revisions(version,bundle,content_hashes,publisher,created_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, version, string(raw), string(hashJSON), p.ID, at)
	if err != nil {
		return out, err
	}
	var result sql.Result
	if c.ExpectedRevision == 0 {
		result, err = tx.ExecContext(ctx, `INSERT INTO legal_current(singleton,revision,version) VALUES(true,1,$1) ON CONFLICT DO NOTHING`, version)
	} else {
		result, err = tx.ExecContext(ctx, `UPDATE legal_current SET revision=revision+1,version=$2 WHERE singleton AND revision=$1`, c.ExpectedRevision, version)
	}
	if err != nil {
		return out, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return out, err
	}
	if n != 1 {
		return out, ErrLegalRevision
	}
	// Publication and the already configured R1 acceptance version move atomically.
	// New trial/sales programmes are NOT enabled by publishing documents.
	_, err = tx.ExecContext(ctx, `UPDATE benefit_configuration SET legal_version=$1,revision=revision+1 WHERE singleton`, version)
	if err != nil {
		return out, err
	}
	if err = refundAudit(ctx, tx, c.ID, p.ID, c.Reason, "legal_published", map[string]any{"version": version, "expected_revision": c.ExpectedRevision, "revision": c.ExpectedRevision + 1, "approval_ref": b.Seller.ApprovalRef}, at); err != nil {
		return out, err
	}
	return legalPublication(version, c.ExpectedRevision+1, at), tx.Commit()
}
func (s *LegalArchive) Current(ctx context.Context) (LegalPublication, error) {
	var v string
	var revision int64
	var publishedAt time.Time
	err := s.db.QueryRowContext(ctx, `SELECT c.version,c.revision,r.created_at FROM legal_current c JOIN legal_revisions r ON r.version=c.version WHERE c.singleton`).Scan(&v, &revision, &publishedAt)
	if err != nil {
		return LegalPublication{}, err
	}
	if _, _, err = s.Revision(ctx, v); err != nil {
		return LegalPublication{}, err
	}
	return legalPublication(v, revision, publishedAt), nil
}

// History returns immutable published editions, newest first. Every bundle is
// revalidated against its stored digest before any metadata is exposed.
func (s *LegalArchive) History(ctx context.Context, limit int) ([]LegalRevisionSummary, error) {
	if limit < 0 || limit > 10000 {
		return nil, ErrLegalRevision
	}
	current, err := s.Current(ctx)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	query := `SELECT version,created_at FROM legal_revisions ORDER BY created_at DESC,version DESC`
	args := []any{}
	if limit > 0 {
		query += ` LIMIT $1`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type entry struct {
		version string
		at      time.Time
	}
	entries := make([]entry, 0, limit)
	for rows.Next() {
		var item entry
		if err := rows.Scan(&item.version, &item.at); err != nil {
			return nil, err
		}
		entries = append(entries, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	items := make([]LegalRevisionSummary, 0, len(entries))
	for _, entry := range entries {
		bundle, _, err := s.Revision(ctx, entry.version)
		if err != nil {
			return nil, err
		}
		items = append(items, LegalRevisionSummary{Version: entry.version, URLs: legalPublication(entry.version, 0, entry.at).URLs, PublishedAt: entry.at.UTC(), Current: current.Version == entry.version, Seller: bundle.Seller})
	}
	return items, nil
}

type legalRows interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *LegalArchive) Revision(ctx context.Context, version string) (LegalBundle, map[string]string, error) {
	return readLegalRevision(ctx, s.db, version)
}
func readLegalRevision(ctx context.Context, reader legalRows, version string) (LegalBundle, map[string]string, error) {
	var b LegalBundle
	if len(version) != 64 {
		return b, nil, ErrLegalRevision
	}
	if _, err := hex.DecodeString(version); err != nil {
		return b, nil, ErrLegalRevision
	}
	var raw, storedHashes []byte
	if err := reader.QueryRowContext(ctx, `SELECT bundle,content_hashes FROM legal_revisions WHERE version=$1`, version).Scan(&raw, &storedHashes); err != nil {
		return b, nil, err
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, nil, ErrLegalRevision
	}
	actual, hashes, _, err := freezeLegal(b)
	if err != nil || actual != version {
		return LegalBundle{}, nil, ErrLegalRevision
	}
	var stored map[string]string
	if json.Unmarshal(storedHashes, &stored) != nil || len(stored) != 3 {
		return LegalBundle{}, nil, ErrLegalRevision
	}
	for k, v := range hashes {
		if stored[k] != v {
			return LegalBundle{}, nil, ErrLegalRevision
		}
	}
	return b, hashes, nil
}
func (s *LegalArchive) Document(ctx context.Context, version, kind string) (string, string, error) {
	if kind != "terms" && kind != "rules" && kind != "privacy" {
		return "", "", ErrLegalRevision
	}
	b, hashes, err := s.Revision(ctx, version)
	if err != nil {
		return "", "", err
	}
	text := b.Terms
	if kind == "rules" {
		text = b.Rules
	}
	if kind == "privacy" {
		text = b.Privacy
	}
	return text, hashes[kind], nil
}

func requireLegalHead(ctx context.Context, reader legalRows, expected string, strict bool) error {
	var current string
	err := reader.QueryRowContext(ctx, `SELECT version FROM legal_current WHERE singleton`).Scan(&current)
	if err == sql.ErrNoRows && !strict {
		return nil
	}
	if err != nil {
		return ErrLegalRevision
	}
	if expected != "" && current != expected {
		return ErrLegalRevision
	}
	_, _, err = readLegalRevision(ctx, reader, current)
	return err
}
