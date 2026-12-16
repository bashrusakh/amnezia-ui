package panel

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"amnezia-ui/internal/i18n"
)

// followRedirect performs the browser's GET after a 303, carrying the session
// and any cookies the mutation response set (e.g. the flash session).
func (e *env) followRedirect(t *testing.T, rec *httptest.ResponseRecorder, sess *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("mutation = %d, want 303; body: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		cookies = []*http.Cookie{sess}
	}
	return e.do("GET", rec.Header().Get("Location"), nil, cookies...)
}

// requireMarker checks a rendered clients page for the list context hooks the
// page script restores into (search/filter/sort controls and row facts).
func requireMarker(t *testing.T, name, body string, want bool, marker string) {
	t.Helper()
	if got := strings.Contains(body, marker); got != want {
		t.Errorf("%s: contains(%q) = %v, want %v", name, marker, got, want)
	}
}

// TestClientCreateReturnsToListWithActiveContext: a real POST create answers
// 303 -> /clients, and the returned list is the full context page (controls,
// roster facts, the new row, the unsaved-neighbor hint) plus its flash. The
// active search/filter/sort values themselves live in the page script; their
// save/restore is pinned by tests/clients-regression.test.cjs.
func TestClientCreateReturnsToListWithActiveContext(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	rec := e.do("POST", "/clients", url.Values{"name": {"alice"}, "notes": {"home"}}, sess)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/clients" {
		t.Fatalf("POST /clients = %d loc %q, want 303 /clients", rec.Code, loc)
	}
	id := rec.Header().Get("X-Client-Id")

	page := e.followRedirect(t, rec, sess)
	if page.Code != http.StatusOK {
		t.Fatalf("GET /clients after create = %d", page.Code)
	}
	body := page.Body.String()
	for _, marker := range []string{
		`id="clients-search"`, `id="clients-filter"`, `id="clients-sort"`,
		`data-search="alice`, `data-enabled="1"`,
		`action="/clients/` + id + `/metadata"`,
		`data-unsaved-confirm="`,
		i18n.T(i18n.LangRU, "flash.client_created"),
	} {
		requireMarker(t, "create/success", body, true, marker)
	}
}

// TestClientDeleteReturnsToListWithoutDeletedTarget: delete returns to the
// list; the deleted row (and its management target) is gone while the
// survivor stays, so a restored filter can never resolve to the deleted id.
func TestClientDeleteReturnsToListWithoutDeletedTarget(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	alice, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})
	bob, _ := e.createClient(t, sess, url.Values{"name": {"bob"}})

	rec := e.do("POST", "/clients/"+alice+"/delete", nil, sess)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/clients" {
		t.Fatalf("delete = %d loc %q, want 303 /clients", rec.Code, loc)
	}
	page := e.followRedirect(t, rec, sess)
	body := page.Body.String()
	requireMarker(t, "delete/success", body, false, `/clients/`+alice+`/metadata`)
	requireMarker(t, "delete/success", body, false, `id="manage-`+alice+`"`)
	requireMarker(t, "delete/success", body, true, `/clients/`+bob+`/metadata`)
	requireMarker(t, "delete/success", body, true, i18n.T(i18n.LangRU, "flash.client_deleted"))
}

// TestClientBulkReturnsToList: a real bulk POST returns to the list with the
// completed counters; only the posted ids disappear.
func TestClientBulkReturnsToList(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	keep, _ := e.createClient(t, sess, url.Values{"name": {"keep"}})
	gone1, _ := e.createClient(t, sess, url.Values{"name": {"gone-one"}})
	gone2, _ := e.createClient(t, sess, url.Values{"name": {"gone-two"}})

	rec := e.do("POST", "/clients/bulk", url.Values{
		"action": {"delete"}, "id": {gone1, gone2},
	}, sess)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/clients" {
		t.Fatalf("bulk = %d loc %q, want 303 /clients", rec.Code, loc)
	}
	body := e.followRedirect(t, rec, sess).Body.String()
	for _, gone := range []string{gone1, gone2} {
		requireMarker(t, "bulk/success", body, false, `/clients/`+gone+`/metadata`)
	}
	requireMarker(t, "bulk/success", body, true, `/clients/`+keep+`/metadata`)
	requireMarker(t, "bulk/success", body, true, i18n.T(i18n.LangRU, "flash.clients_bulk", 2, 2))
}

// TestDeletingLastVisibleObjectReturnsEmptyList: deleting the only remaining
// object returns the defined empty state (no roster, no dangling target), not
// an error page and not a list promising a row that no longer exists.
func TestDeletingLastVisibleObjectReturnsEmptyList(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"only"}})

	page := e.followRedirect(t, e.do("POST", "/clients/"+id+"/delete", nil, sess), sess)
	body := page.Body.String()
	requireMarker(t, "delete/last", body, true, `id="clients-empty"`)
	requireMarker(t, "delete/last", body, false, `id="clients-roster"`)
	requireMarker(t, "delete/last", body, false, `id="manage-`+id+`"`)
}

// TestListMutationErrorPaths: a re-rendered error keeps the list context page
// (create validation), an unknown target is a 404, and an unknown bulk action
// returns to the list with the error flash.
func TestListMutationErrorPaths(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	keep, _ := e.createClient(t, sess, url.Values{"name": {"keep"}})

	rec := e.do("POST", "/clients", url.Values{"name": {"   "}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("invalid create = %d, want 200 re-render", rec.Code)
	}
	body := rec.Body.String()
	requireMarker(t, "create/error", body, true, `id="err-client-name"`)
	requireMarker(t, "create/error", body, true, `id="clients-search"`)
	requireMarker(t, "create/error", body, true, `/clients/`+keep+`/metadata`)

	if rec := e.do("POST", "/clients/0123456789abcdef/delete", nil, sess); rec.Code != http.StatusNotFound {
		t.Fatalf("delete unknown = %d, want 404", rec.Code)
	}

	rec = e.do("POST", "/clients/bulk", url.Values{"action": {"nope"}, "id": {keep}}, sess)
	page := e.followRedirect(t, rec, sess)
	requireMarker(t, "bulk/error", page.Body.String(), true, i18n.T(i18n.LangRU, "flash.error"))
	requireMarker(t, "bulk/error", page.Body.String(), true, `/clients/`+keep+`/metadata`)
}
