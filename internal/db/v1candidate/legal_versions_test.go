package v1candidate

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/url"
	"os"
	osexec "os/exec"
	"path/filepath"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/service"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Synthetic documents exercise the complete archive and restore path.
func TestLegalVersionsSQLPreparedEdition(t *testing.T) {
	root := "testdata/legal"
	raw, err := os.ReadFile(filepath.Join(root, "edition.json"))
	require.NoError(t, err)
	var edition struct {
		Edition     string      `json:"edition"`
		Publication string      `json:"publication"`
		Seller      LegalSeller `json:"seller"`
		Documents   map[string]struct {
			File   string `json:"file"`
			SHA256 string `json:"sha256"`
		} `json:"documents"`
		ArchiveGroups map[string][]string `json:"archive_groups"`
		ArchiveSHA256 map[string]string   `json:"archive_sha256"`
	}
	require.NoError(t, json.Unmarshal(raw, &edition))
	require.Equal(t, "NOT_PUBLISHED", edition.Publication)
	require.Equal(t, "SYNTHETIC SELLER", edition.Seller.Name)
	require.Equal(t, "legal@example.test", edition.Seller.Contact)
	b := LegalBundle{Seller: edition.Seller}
	texts := map[string]string{}
	require.Len(t, edition.Documents, 9)
	for _, kind := range []string{"terms", "subscriptions", "rules", "aup", "privacy", "processing", "complaints", "security", "sla"} {
		doc, ok := edition.Documents[kind]
		require.True(t, ok)
		require.Equal(t, filepath.Base(doc.File), doc.File)
		data, err := os.ReadFile(filepath.Join(root, doc.File))
		require.NoError(t, err)
		require.Equal(t, doc.SHA256, legalDigest(data))
		require.Contains(t, string(data), edition.Edition)
		require.Contains(t, string(data), edition.Seller.Contact)
		require.NotContains(t, string(data), "[ЗАПОЛНИТЬ")
		texts[kind] = string(data)
	}
	groups := map[string]string{}
	seen := map[string]bool{}
	for _, kind := range []string{"terms", "rules", "privacy"} {
		var parts []string
		for _, doc := range edition.ArchiveGroups[kind] {
			require.Contains(t, texts, doc)
			require.False(t, seen[doc], "document must belong to exactly one archive group")
			seen[doc] = true
			parts = append(parts, texts[doc])
		}
		require.NotEmpty(t, parts)
		groups[kind] = strings.Join(parts, "\n\n")
		require.Equal(t, edition.ArchiveSHA256[kind], legalDigest([]byte(groups[kind])))
	}
	require.Len(t, seen, 9)
	b.Terms, b.Rules, b.Privacy = groups["terms"], groups["rules"], groups["privacy"]
	db, _, _, now, _, _, _, _ := runtimeFixture(t)
	arc, err := NewLegalArchive(context.Background(), db, func() time.Time { return *now }, &legalFixtureAuthority{})
	require.NoError(t, err)
	first, err := arc.Publish(salesOwner(*now), LegalPublishCommand{id(19400), "fixture_prepared_text", 0}, b)
	require.NoError(t, err)
	for kind, want := range groups {
		got, hash, err := arc.Document(context.Background(), first.Version, kind)
		require.NoError(t, err)
		require.Equal(t, want, got)
		require.Equal(t, edition.ArchiveSHA256[kind], hash)
		require.Equal(t, "/api/public/legal/"+first.Version+"/"+kind, first.URLs[kind])
	}
	b.Terms += "\nTEST-ONLY next edition; not a public document\n"
	next, err := arc.Publish(salesOwner(*now), LegalPublishCommand{id(19401), "fixture_changed_text", 1}, b)
	require.NoError(t, err)
	require.NotEqual(t, first.Version, next.Version)
	old, _, err := arc.Document(context.Background(), first.Version, "terms")
	require.NoError(t, err)
	require.Equal(t, groups["terms"], old)

	// Actual PostgreSQL archive roundtrip of both editions, including exact legal
	// bytes/current pointer; no claim about production backup freshness or gates.
	base, err := url.Parse(os.Getenv("INTEGRATION_DATABASE_URL"))
	require.NoError(t, err)
	var name string
	require.NoError(t, db.QueryRow(`SELECT current_database()`).Scan(&name))
	source := *base
	source.Path = "/" + name
	tool := func(name string, input []byte, args ...string) []byte {
		t.Helper()
		command := osexec.CommandContext(t.Context(), name, args...)
		command.Stdin = bytes.NewReader(input)
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		require.NoError(t, command.Run(), "%s", stderr.String())
		return stdout.Bytes()
	}
	dump := tool("pg_dump", nil, "--format=custom", "--dbname="+source.String())
	require.NotEmpty(t, dump)
	targetName := "legal_restore_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exec(t, db, `CREATE DATABASE `+targetName)
	targetURL := *base
	targetURL.Path = "/" + targetName
	target, err := sql.Open("postgres", targetURL.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, target.Close())
		exec(t, db, `DROP DATABASE `+targetName)
	})
	tool("pg_restore", dump, "--exit-on-error", "--single-transaction", "--dbname="+targetURL.String())
	restored, err := NewLegalArchive(t.Context(), target, func() time.Time { return *now }, &legalFixtureAuthority{})
	require.NoError(t, err)
	current, err := restored.Current(t.Context())
	require.NoError(t, err)
	require.Equal(t, next, current)
	for kind, want := range groups {
		got, hash, err := restored.Document(t.Context(), first.Version, kind)
		require.NoError(t, err)
		require.Equal(t, want, got)
		require.Equal(t, edition.ArchiveSHA256[kind], hash)
	}
	changed, _, err := restored.Document(t.Context(), next.Version, "terms")
	require.NoError(t, err)
	require.Equal(t, b.Terms, changed)
}

type legalFixtureAuthority struct{ deny atomic.Bool }

func (a *legalFixtureAuthority) AuthorizeLegalPublication(_ context.Context, _ *sql.Tx, p actor.Principal, _ LegalBundle) error {
	if a.deny.Load() {
		return errors.New("fixture_unapproved_seller_process")
	}
	return p.Authorize(actor.Owner, "")
}
func legalFixtureBundle() LegalBundle {
	return LegalBundle{Seller: LegalSeller{Name: "SYNTHETIC SELLER NOT REAL", Form: "self_employed", Contact: "synthetic@example.test", SettlementProcess: "SYNTHETIC document procedure, not a public promise", ManualRefundProcess: "SYNTHETIC controlled manual refund, no real operation", ApprovalRef: "fixture_seller_process_approval"}, Terms: "SYNTHETIC terms\r\nno commercial promise", Rules: "SYNTHETIC periods GB seats manual-refund rules", Privacy: "SYNTHETIC privacy"}
}
func TestLegalVersionsSQLImmutableReplayAndConcurrentPublication(t *testing.T) {
	db, _, _, now, _, _, _, _ := runtimeFixture(t)
	auth := &legalFixtureAuthority{}
	arc, err := NewLegalArchive(context.Background(), db, func() time.Time { return *now }, auth)
	require.NoError(t, err)
	b := legalFixtureBundle()
	c := LegalPublishCommand{id(19000), "fixture_approval", 0}
	owner := salesOwner(*now)
	first, err := arc.Publish(owner, c, b)
	require.NoError(t, err)
	repeated, err := arc.Publish(owner, c, b)
	require.NoError(t, err)
	require.Equal(t, first, repeated)
	b.Terms += "\nSYNTHETIC second edition"
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for n := 0; n < 2; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, e := arc.Publish(owner, LegalPublishCommand{id(19001 + n), "fixture_update", 1}, b)
			errs <- e
		}(n)
	}
	wg.Wait()
	close(errs)
	passed, failed := 0, 0
	for e := range errs {
		if e == nil {
			passed++
		} else {
			failed++
		}
	}
	require.Equal(t, 1, passed)
	require.Equal(t, 1, failed)
	current, err := arc.Current(context.Background())
	require.NoError(t, err)
	require.NotEqual(t, first.Version, current.Version)
	old, hash, err := arc.Document(context.Background(), first.Version, "terms")
	require.NoError(t, err)
	require.Equal(t, legalFixtureBundle().Terms, old)
	require.Equal(t, legalDigest([]byte(old)), hash)
	_, err = arc.Publish(owner, c, legalFixtureBundle())
	require.NoError(t, err)
	still, err := arc.Current(context.Background())
	require.NoError(t, err)
	require.Equal(t, current, still)
	reject(t, db, `UPDATE legal_revisions SET bundle='{}' WHERE version=$1`, first.Version)
	reject(t, db, `DELETE FROM legal_revisions WHERE version=$1`, first.Version)
}
func TestLegalVersionsSQLPublicationConsentSwitchAndAuditRollback(t *testing.T) {
	db, _, c, now, a, r, _, _ := runtimeFixture(t)
	self := promoOwner(c.OwnerID)
	runtimeAccept(t, r, c.OwnerID)
	arc, err := NewLegalArchive(context.Background(), db, func() time.Time { return *now }, &legalFixtureAuthority{})
	require.NoError(t, err)
	first, err := arc.Publish(salesOwner(*now), LegalPublishCommand{id(19100), "fixture_first", 0}, legalFixtureBundle())
	require.NoError(t, err)
	strict, err := NewLegalBenefitRuntime(context.Background(), a, r.authority, "fixture-benefit-worker", r.retry)
	require.NoError(t, err)
	onboarding, err := service.NewR1OnboardingService(strict)
	require.NoError(t, err)
	require.ErrorIs(t, onboarding.Accept(self, uuid.MustParse(c.OwnerID), "legal-v1", "web"), service.ErrLegalVersionChanged)
	require.NoError(t, onboarding.Accept(self, uuid.MustParse(c.OwnerID), first.Version, "web"))
	b := legalFixtureBundle()
	b.Rules += "\nSYNTHETIC revised rules"
	exec(t, db, `CREATE FUNCTION fail_legal_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='legal_published' THEN RAISE EXCEPTION 'fixture legal audit fault'; END IF; RETURN NEW; END $$;CREATE TRIGGER fail_legal_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION fail_legal_audit()`)
	_, err = arc.Publish(salesOwner(*now), LegalPublishCommand{id(19101), "fixture_failed", 1}, b)
	require.Error(t, err)
	current, err := arc.Current(context.Background())
	require.NoError(t, err)
	require.Equal(t, first, current)
	var version string
	require.NoError(t, db.QueryRow(`SELECT legal_version FROM benefit_configuration`).Scan(&version))
	require.Equal(t, first.Version, version)
	exec(t, db, `DROP TRIGGER fail_legal_audit ON admin_audit;DROP FUNCTION fail_legal_audit()`)
	next, err := arc.Publish(salesOwner(*now), LegalPublishCommand{id(19101), "fixture_failed", 1}, b)
	require.NoError(t, err)
	require.ErrorIs(t, onboarding.Accept(self, uuid.MustParse(c.OwnerID), first.Version, "web"), service.ErrLegalVersionChanged)
	require.NoError(t, onboarding.Accept(self, uuid.MustParse(c.OwnerID), next.Version, "miniapp"))
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM benefit_trials`).Scan(&count))
	require.Equal(t, 1, count)
	stored, _, err := arc.Revision(context.Background(), first.Version)
	require.NoError(t, err)
	require.Equal(t, legalFixtureBundle(), stored)
}
func TestLegalVersionsSQLUnapprovedMissingOrCorruptArchiveCloses(t *testing.T) {
	db, _, c, now, a, r, _, _ := runtimeFixture(t)
	auth := &legalFixtureAuthority{}
	auth.deny.Store(true)
	arc, err := NewLegalArchive(context.Background(), db, func() time.Time { return *now }, auth)
	require.NoError(t, err)
	_, err = NewLegalBenefitRuntime(context.Background(), a, r.authority, "fixture-benefit-worker", r.retry)
	require.Error(t, err)
	_, err = arc.Publish(salesOwner(*now), LegalPublishCommand{id(19200), "fixture_pending_approval", 0}, legalFixtureBundle())
	require.Error(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM legal_revisions`).Scan(&count))
	require.Zero(t, count)
	auth.deny.Store(false)
	published, err := arc.Publish(salesOwner(*now), LegalPublishCommand{id(19200), "fixture_pending_approval", 0}, legalFixtureBundle())
	require.NoError(t, err)
	require.NoError(t, r.Accept(promoOwner(c.OwnerID), uuid.MustParse(c.OwnerID), published.Version, "web"))
	// Simulate an incomplete/corrupt RESTORE only in this owned disposable DB.
	exec(t, db, `ALTER TABLE legal_revisions DISABLE TRIGGER immutable_legal_revision;UPDATE legal_revisions SET content_hashes='{}';ALTER TABLE legal_revisions ENABLE TRIGGER immutable_legal_revision`)
	_, _, err = arc.Document(context.Background(), published.Version, "privacy")
	require.ErrorIs(t, err, ErrLegalRevision)
	require.ErrorIs(t, r.Accept(promoOwner(c.OwnerID), uuid.MustParse(c.OwnerID), published.Version, "web"), service.ErrDocumentsUnavailable)
	require.Error(t, r.Run(context.Background(), 20))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM access_periods`).Scan(&count))
	require.Zero(t, count)
	_, err = NewLegalArchive(context.Background(), db, func() time.Time { return *now }, nil)
	require.Error(t, err)
}
