package r1profile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
)

func templateRequest(f *canonicalAuthFixture, method, path, body, revision string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/admin/support/templates"+path, strings.NewReader(body))
	r.Host = "my.example.test"
	r.Header.Set("Content-Type", "application/json")
	if revision != "" {
		r.Header.Set("If-Match", revision)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(w, r)
	return w
}
func templateList(t *testing.T, f *canonicalAuthFixture, cookie *http.Cookie) []supportdto.Template {
	t.Helper()
	r := templateRequest(f, "GET", "", "", "", cookie)
	require.Equal(t, 200, r.Code, r.Body.String())
	var rows []supportdto.Template
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &rows))
	require.NotNil(t, rows)
	return rows
}
func TestCanonicalSupportTemplatesSQLOwnerWritesStaffReadsAndSafeAudit(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	owner, _ := supportStaffSecurityFixture(t, f, "admin")
	moderator, _ := supportStaffSecurityFixture(t, f, "moderator")
	require.Equal(t, 401, templateRequest(f, "GET", "", "", "", nil).Code)
	require.Empty(t, templateList(t, f, moderator))
	body := `{"title":"Помощь <>&","text":"Личный текст шаблона & <b>literal</b>"}`
	require.Equal(t, 403, templateRequest(f, "POST", "", body, "", moderator).Code)
	response := templateRequest(f, "POST", "", body, "", owner)
	require.Equal(t, 200, response.Code, response.Body.String())
	rows := templateList(t, f, moderator)
	require.Len(t, rows, 1)
	saved := rows[0]
	require.Equal(t, "Помощь <>&", saved.Title)
	require.Equal(t, "Личный текст шаблона & <b>literal</b>", saved.Text)
	require.NotEmpty(t, saved.Revision)
	query := "?id=" + strconv.Itoa(saved.ID)
	require.Equal(t, 200, templateRequest(f, "HEAD", query, "", saved.Revision, owner).Code)
	require.Len(t, templateList(t, f, owner), 1, "HEAD must never dispatch a deletion")
	require.Equal(t, 403, templateRequest(f, "DELETE", query, "", saved.Revision, moderator).Code)
	require.Equal(t, 428, templateRequest(f, "DELETE", query, "", "", owner).Code)
	for _, revision := range []string{"*", "W/" + saved.Revision, saved.Revision + ",other"} {
		require.Equal(t, 400, templateRequest(f, "DELETE", query, "", revision, owner).Code)
	}
	require.Equal(t, 409, templateRequest(f, "DELETE", query, "", "stale", owner).Code)
	require.Equal(t, 200, templateRequest(f, "DELETE", query, "", `"`+saved.Revision+`"`, owner).Code)
	require.Empty(t, templateList(t, f, moderator))
	var audit string
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*),COALESCE(string_agg(safe_diff::text,','),'') FROM admin_audit WHERE action IN ('support_template_created','support_template_deleted')`).Scan(&count, &audit))
	require.Equal(t, 2, count)
	require.NotContains(t, audit, saved.Title)
	require.NotContains(t, audit, saved.Text)
}
func TestCanonicalSupportTemplatesSQLStampsRejectContentAndIDABA(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	owner, _ := supportStaffSecurityFixture(t, f, "admin")
	body := `{"title":"Same title","text":"Same content"}`
	require.Equal(t, 200, templateRequest(f, "POST", "", body, "", owner).Code)
	saved := templateList(t, f, owner)[0]
	query := "?id=" + strconv.Itoa(saved.ID)
	_, err := f.f.DB.Exec(`UPDATE support_templates SET text='different' WHERE id=$1;`, saved.ID)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE support_templates SET text='Same content' WHERE id=$1`, saved.ID)
	require.NoError(t, err)
	require.Equal(t, 409, templateRequest(f, "DELETE", query, "", saved.Revision, owner).Code)
	current := templateList(t, f, owner)[0]
	require.NotEqual(t, saved.Revision, current.Revision)
	require.Equal(t, 200, templateRequest(f, "DELETE", query, "", current.Revision, owner).Code)
	_, err = f.f.DB.Exec(`SELECT setval('support_templates_id_seq',$1,false)`, saved.ID)
	require.NoError(t, err)
	require.Equal(t, 200, templateRequest(f, "POST", "", body, "", owner).Code)
	replacement := templateList(t, f, owner)[0]
	require.Equal(t, saved.ID, replacement.ID)
	require.NotEqual(t, saved.Revision, replacement.Revision)
	require.Equal(t, 409, templateRequest(f, "DELETE", query, "", saved.Revision, owner).Code)
	require.Len(t, templateList(t, f, owner), 1)
}
func TestCanonicalSupportTemplatesSQLBoundsAuditRollbackAndDemotion(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	owner, id := supportStaffSecurityFixture(t, f, "admin")
	for _, body := range []string{`{}`, `{"title":"x","text":" "}`, `{"title":"x","text":"x","role":"admin"}`, `{"title":"x","text":"\u0000"}`} {
		require.Equal(t, 400, templateRequest(f, "POST", "", body, "", owner).Code)
	}
	payload, _ := json.Marshal(map[string]string{"title": strings.Repeat("Ж", 101), "text": "x"})
	require.Equal(t, 400, templateRequest(f, "POST", "", string(payload), "", owner).Code)
	payload, _ = json.Marshal(map[string]string{"title": strings.Repeat("Ж", 100), "text": strings.Repeat("Ж", 4096)})
	_, err := f.f.DB.Exec(`CREATE FUNCTION skip_support_template_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action IN ('support_template_created','support_template_deleted') THEN RETURN NULL; END IF; RETURN NEW; END $$; CREATE TRIGGER skip_support_template_audit BEFORE INSERT ON admin_audit FOR EACH ROW EXECUTE FUNCTION skip_support_template_audit()`)
	require.NoError(t, err)
	require.Equal(t, 503, templateRequest(f, "POST", "", string(payload), "", owner).Code)
	require.Empty(t, templateList(t, f, owner))
	_, err = f.f.DB.Exec(`ALTER TABLE admin_audit DISABLE TRIGGER skip_support_template_audit`)
	require.NoError(t, err)
	require.Equal(t, 200, templateRequest(f, "POST", "", string(payload), "", owner).Code)
	saved := templateList(t, f, owner)[0]
	query := "?id=" + strconv.Itoa(saved.ID)
	_, err = f.f.DB.Exec(`CREATE FUNCTION skip_template_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$; CREATE TRIGGER skip_template_delete BEFORE DELETE ON support_templates FOR EACH ROW EXECUTE FUNCTION skip_template_delete()`)
	require.NoError(t, err)
	require.Equal(t, 503, templateRequest(f, "DELETE", query, "", saved.Revision, owner).Code)
	require.Len(t, templateList(t, f, owner), 1)
	_, err = f.f.DB.Exec(`DROP TRIGGER skip_template_delete ON support_templates;DROP FUNCTION skip_template_delete()`)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`ALTER TABLE admin_audit ENABLE TRIGGER skip_support_template_audit`)
	require.NoError(t, err)
	require.Equal(t, 503, templateRequest(f, "DELETE", query, "", saved.Revision, owner).Code)
	require.Len(t, templateList(t, f, owner), 1)
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	p := actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(id), Role: "admin"}.WithStaffSession(repository.SessionTokenDigest(owner.Value), f.now, f.now.Add(time.Hour))
	ctx := context.WithValue(actor.WithContext(t.Context(), p), supportSessionKey{}, supportSession{epoch: epoch})
	_, err = f.f.DB.Exec(`DROP TRIGGER skip_support_template_audit ON admin_audit;DROP FUNCTION skip_support_template_audit()`)
	require.NoError(t, err)
	store, err := v1candidate.NewSupportStore(t.Context(), f.f.DB, canonicalSupportAuthority{f.auth.Now}, f.auth.Now)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, id)
	require.NoError(t, err)
	require.ErrorIs(t, store.CreateTemplate(ctx, "stale", "stale"), actor.ErrForbidden)
	require.ErrorIs(t, store.DeleteTemplate(ctx, saved.ID, saved.Revision), actor.ErrForbidden)
	require.Equal(t, 403, templateRequest(f, "POST", "", string(payload), "", owner).Code)
}
