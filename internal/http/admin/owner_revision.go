package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/httputil"
	"sort"
	"strings"
)

// Existing JSON revision and If-Match transports retain their opaque token.
// Missing preconditions are always rejected before beginning a mutation.
func requireOwnerRevision(w http.ResponseWriter, revision string) bool {
	if strings.TrimSpace(revision) == "" || revision == `""` {
		httputil.RespondError(w, 428, "Укажите актуальную revision; обновите данные перед изменением")
		return false
	}
	if len(revision) > 128 || revision == "*" || strings.HasPrefix(revision, "W/") || strings.ContainsAny(revision, ",\r\n") {
		httputil.RespondError(w, 400, "Неверная revision")
		return false
	}
	return true
}
func deleteOwnerRevision(r *http.Request) string { return strings.Trim(r.Header.Get("If-Match"), `"`) }

// Only changed field names leave the handler. Raw values are used locally for
// comparison and are never handed to audit storage (including template text).
func ownerChangedFields(before, after any, names ...string) []string {
	toMap := func(v any) map[string]any {
		raw, _ := json.Marshal(v)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return m
	}
	old, next := toMap(before), toMap(after)
	fields := []string{}
	for _, name := range names {
		if !reflect.DeepEqual(old[name], next[name]) {
			fields = append(fields, name)
		}
	}
	sort.Strings(fields)
	return fields
}

func ownerMutationDenied(w http.ResponseWriter, err error) bool {
	if errors.Is(err, actor.ErrForbidden) {
		httputil.RespondError(w, 403, "Доступ владельца отозван; изменение не сохранено")
		return true
	}
	return false
}
