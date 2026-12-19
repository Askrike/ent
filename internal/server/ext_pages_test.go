package server

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/api"
)

type pageExtension struct {
	fakeExtension
	entries []extend.PageEntry
	page    extend.Page
	result  extend.ActionResult
	fail    error

	pmu      sync.Mutex
	requests []extend.PageRequest
	actions  []extend.ActionRequest
}

func (p *pageExtension) Pages() []extend.PageEntry { return p.entries }

func (p *pageExtension) Page(ctx context.Context, req extend.PageRequest) (extend.Page, error) {
	p.pmu.Lock()
	p.requests = append(p.requests, req)
	p.pmu.Unlock()
	return p.page, p.fail
}

func (p *pageExtension) Act(ctx context.Context, req extend.ActionRequest) (extend.ActionResult, error) {
	p.pmu.Lock()
	p.actions = append(p.actions, req)
	p.pmu.Unlock()
	return p.result, p.fail
}

func billingPages() *pageExtension {
	return &pageExtension{
		fakeExtension: fakeExtension{name: "billing"},
		entries: []extend.PageEntry{
			{ID: "billing", Title: "Billing", Place: extend.PlaceSettings, Keywords: []string{"plan", "invoices"}},
			{ID: "customers", Title: "Billing", Place: extend.PlaceAdmin},
			{ID: "customer", Title: "Billing", Place: extend.PlaceAdminUser},
		},
		page: extend.Page{Sections: []extend.Section{{
			Title: "Balance",
			Stats: []extend.Stat{{Label: "Balance", Value: "$4.00", Tone: "loud"}},
			Table: &extend.Table{
				Columns: []extend.Column{{Label: "Sandbox"}, {Label: "Cost", Numeric: true}},
				Rows: []extend.TableRow{
					{Cells: []string{"web", "$1.00", "extra"}, Href: "/sandboxes/web"},
					{Cells: []string{"evil"}, Href: "javascript:alert(1)"},
				},
			},
			Fields:  []extend.Field{{Name: "email", Label: "Email", Kind: extend.FieldEmail}, {Name: "bad name", Label: "Bad"}},
			Actions: []extend.PageAction{{ID: "topup", Label: "Add funds", Primary: true, Values: map[string]string{"plan": "p100"}}, {ID: "Bad!", Label: "Nope"}},
		}}, ClearQuery: []string{"ok", " "}},
		result: extend.ActionResult{Message: "Opening checkout.", Open: "https://checkout.example/c/1"},
	}
}

func TestExtensionPagesAreListedByPlaceAndRenderedSafely(t *testing.T) {
	ext := billingPages()
	s := extendedServer(t, ext)
	admin := addUser(t, s, "boss", true)
	alice := addUser(t, s, "alice", false)
	aliceToken := userToken(t, s, alice)

	st := statusWith(t, s, sessionFor(t, s, alice))
	if len(st.Pages) != 1 || !reflect.DeepEqual(st.Pages[0], api.PageRef{Extension: "billing", ID: "billing", Title: "Billing", Place: "settings", Path: "/settings/x/billing/billing", Keywords: []string{"plan", "invoices"}}) {
		t.Fatalf("member pages %+v", st.Pages)
	}
	if st := statusWith(t, s, sessionFor(t, s, admin)); len(st.Pages) != 3 || st.Pages[1].Path != "/admin/x/billing/customers" || st.Pages[2].Path != "" {
		t.Fatalf("admin pages %+v", st.Pages)
	}
	if st := statusWith(t, s, nil); len(st.Pages) != 0 {
		t.Fatalf("signed out pages %+v", st.Pages)
	}

	page := decode[api.Page](t, call(s, "GET", "/api/v1/pages/billing/billing?ok=topup&bad%20key=x", aliceToken))
	if page.Title != "Billing" || len(page.Sections) != 1 || len(page.ClearQuery) != 1 || page.ClearQuery[0] != "ok" {
		t.Fatalf("page %+v", page)
	}
	sec := page.Sections[0]
	if sec.Stats[0].Tone != "" {
		t.Fatalf("an unknown tone passed: %+v", sec.Stats)
	}
	if len(sec.Table.Rows) != 2 || len(sec.Table.Rows[0].Cells) != 2 || sec.Table.Rows[0].Href != "https://ent.example.com/sandboxes/web" || sec.Table.Rows[1].Href != "" || len(sec.Table.Rows[1].Cells) != 2 {
		t.Fatalf("table %+v", sec.Table)
	}
	if len(sec.Fields) != 1 || sec.Fields[0].Kind != "email" || len(sec.Actions) != 1 || sec.Actions[0].Values["plan"] != "p100" {
		t.Fatalf("fields %+v actions %+v", sec.Fields, sec.Actions)
	}
	req := ext.requests[0]
	if req.ID != "billing" || req.Viewer.ID != alice.ID || req.Subject != "" || req.Query["ok"] != "topup" || len(req.Query) != 1 {
		t.Fatalf("request %+v", req)
	}

	for _, path := range []string{"/api/v1/pages/billing/customers", "/api/v1/pages/billing/nope", "/api/v1/pages/other/billing"} {
		if rec := call(s, "GET", path, aliceToken); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	for _, path := range []string{"/api/v1/admin/pages/billing/customers", "/api/v1/admin/users/" + alice.ID + "/pages/billing/customer"} {
		if rec := call(s, "GET", path, aliceToken); rec.Code != http.StatusForbidden {
			t.Fatalf("a member opened %s: %d", path, rec.Code)
		}
	}
	if rec := call(s, "GET", "/api/v1/pages/billing/billing", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", rec.Code)
	}
}

func TestExtensionPageActionsCarryValuesAndOnlyOpenSafeLinks(t *testing.T) {
	ext := billingPages()
	s := extendedServer(t, ext)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)

	res := decode[api.PageActionResult](t, callBody(s, "POST", "/api/v1/pages/billing/billing/actions/topup", token, `{"values":{"plan":"p100","email":"a@b.c"}}`))
	if res.Message != "Opening checkout." || res.Open != "https://checkout.example/c/1" {
		t.Fatalf("result %+v", res)
	}
	act := ext.actions[0]
	if act.Page != "billing" || act.Action != "topup" || act.Viewer.ID != alice.ID || act.Values["plan"] != "p100" || act.Values["email"] != "a@b.c" {
		t.Fatalf("action %+v", act)
	}

	ext.result = extend.ActionResult{Open: "javascript:alert(1)"}
	if res := decode[api.PageActionResult](t, callBody(s, "POST", "/api/v1/pages/billing/billing/actions/topup", token, `{}`)); res.Open != "" {
		t.Fatalf("unsafe open passed: %+v", res)
	}
	ext.result = extend.ActionResult{Open: "/settings/x/billing/billing?ok=1"}
	if res := decode[api.PageActionResult](t, callBody(s, "POST", "/api/v1/pages/billing/billing/actions/topup", token, `{}`)); res.Open != "https://ent.example.com/settings/x/billing/billing?ok=1" {
		t.Fatalf("relative open: %+v", res)
	}

	if rec := callBody(s, "POST", "/api/v1/pages/billing/billing/actions/topup", token, `{"values":{"no good":"x"}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad value name: %d", rec.Code)
	}
	if rec := callBody(s, "POST", "/api/v1/pages/billing/billing/actions/topup", token, `{"values":{"v":"`+strings.Repeat("x", pageValueMax+1)+`"}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("long value: %d", rec.Code)
	}

	ext.fail = &extend.Refusal{Message: "Enter a valid email address."}
	rec := callBody(s, "POST", "/api/v1/pages/billing/billing/actions/email", token, `{}`)
	if rec.Code != http.StatusUnprocessableEntity || decode[api.Error](t, rec).Error != "Enter a valid email address." {
		t.Fatalf("refusal: %d %s", rec.Code, rec.Body)
	}
	ext.fail = context.DeadlineExceeded
	rec = callBody(s, "POST", "/api/v1/pages/billing/billing/actions/email", token, `{}`)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "deadline") {
		t.Fatalf("internal error leaked: %d %s", rec.Code, rec.Body)
	}
	rec = call(s, "GET", "/api/v1/pages/billing/billing", token)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "Billing is unavailable") {
		t.Fatalf("failed page: %d %s", rec.Code, rec.Body)
	}
}

func TestAdminPageActionsNameTheirSubjectAndAreAudited(t *testing.T) {
	ext := billingPages()
	s := extendedServer(t, ext)
	admin := addUser(t, s, "boss", true)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, admin)

	page := decode[api.Page](t, call(s, "GET", "/api/v1/admin/users/"+alice.ID+"/pages/billing/customer", token))
	if page.ID != "customer" || ext.requests[0].Subject != alice.ID || ext.requests[0].Viewer.ID != admin.ID {
		t.Fatalf("page %+v requests %+v", page, ext.requests)
	}
	if rec := call(s, "GET", "/api/v1/admin/users/nobody/pages/billing/customer", token); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d", rec.Code)
	}
	if rec := callBody(s, "POST", "/api/v1/admin/users/"+alice.ID+"/pages/billing/customer/actions/grant", token, `{"values":{"amount":"5"}}`); rec.Code != http.StatusOK {
		t.Fatalf("grant: %d %s", rec.Code, rec.Body)
	}
	if act := ext.actions[0]; act.Subject != alice.ID || act.Action != "grant" || act.Values["amount"] != "5" {
		t.Fatalf("action %+v", act)
	}
	if rec := callBody(s, "POST", "/api/v1/admin/pages/billing/customers/actions/sync", token, `{}`); rec.Code != http.StatusOK {
		t.Fatalf("admin page action: %d", rec.Code)
	}
	audit := decode[api.AuditPage](t, call(s, "GET", "/api/v1/admin/audit", token))
	var found []api.AuditEntry
	for _, e := range audit.Entries {
		if e.Action == "extension.action" {
			found = append(found, e)
		}
	}
	if len(found) != 2 {
		t.Fatalf("audit %+v", audit.Entries)
	}
	byTarget := map[string]api.AuditEntry{}
	for _, e := range found {
		byTarget[e.TargetKind] = e
	}
	if u := byTarget["user"]; u.TargetID != alice.ID || u.Details["action"] != "grant" || u.Details["extension"] != "billing" || u.Details["result"] != "Opening checkout." {
		t.Fatalf("user entry %+v", u)
	}
	if x := byTarget["extension"]; x.TargetID != "billing" || x.Details["action"] != "sync" {
		t.Fatalf("extension entry %+v", x)
	}
}

func TestBadPageEntriesStopTheServer(t *testing.T) {
	for _, entries := range [][]extend.PageEntry{
		{{ID: "Billing", Title: "Billing", Place: extend.PlaceSettings}},
		{{ID: "billing", Title: " ", Place: extend.PlaceSettings}},
		{{ID: "billing", Title: "Billing", Place: "sidebar"}},
		{{ID: "billing", Title: "A", Place: extend.PlaceSettings}, {ID: "billing", Title: "B", Place: extend.PlaceAdmin}},
	} {
		ext := &pageExtension{fakeExtension: fakeExtension{name: "billing"}, entries: entries}
		if _, err := loadExtensions([]extend.Extension{ext}); err == nil {
			t.Fatalf("accepted %+v", entries)
		}
	}
}

func TestPublicPagesOpenForEveryoneWithoutActions(t *testing.T) {
	ext := billingPages()
	ext.entries = append(ext.entries, extend.PageEntry{ID: "terms", Title: "Terms", Place: extend.PlacePublic})
	s := extendedServer(t, ext)
	alice := addUser(t, s, "alice", false)

	want := api.PageRef{Extension: "billing", ID: "terms", Title: "Terms", Place: "public", Path: "/pages/terms"}
	for _, cookie := range []*http.Cookie{nil, sessionFor(t, s, alice)} {
		st := statusWith(t, s, cookie)
		if len(st.PublicPages) != 1 || !reflect.DeepEqual(st.PublicPages[0], want) {
			t.Fatalf("public pages %+v", st.PublicPages)
		}
		for _, ref := range st.Pages {
			if ref.Place == "public" {
				t.Fatalf("a public page is listed with settings pages: %+v", st.Pages)
			}
		}
	}

	page := decode[api.Page](t, call(s, "GET", "/api/v1/public/pages/terms", ""))
	if page.Title != "Terms" || len(page.Sections) != 1 || page.Sections[0].Title != "Balance" {
		t.Fatalf("page %+v", page)
	}
	if sec := page.Sections[0]; len(sec.Fields) != 0 || len(sec.Actions) != 0 || len(sec.Stats) != 1 {
		t.Fatalf("a public page kept its form: %+v", sec)
	}
	if ext.requests[0].Viewer.ID != "" {
		t.Fatalf("a visitor was named: %+v", ext.requests[0])
	}
	decode[api.Page](t, call(s, "GET", "/api/v1/public/pages/terms", userToken(t, s, alice)))
	if ext.requests[1].Viewer.ID != alice.ID {
		t.Fatalf("a signed-in viewer was not named: %+v", ext.requests[1])
	}

	for _, path := range []string{"/api/v1/public/pages/billing", "/api/v1/public/pages/nope", "/api/v1/pages/billing/terms"} {
		if rec := call(s, "GET", path, userToken(t, s, alice)); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	if rec := call(s, "POST", "/api/v1/pages/billing/terms/actions/accept", userToken(t, s, alice)); rec.Code != http.StatusNotFound {
		t.Fatalf("a public page took an action: %d", rec.Code)
	}
}

func TestTwoExtensionsCannotPublishTheSamePublicPage(t *testing.T) {
	one := &pageExtension{fakeExtension: fakeExtension{name: "one"}, entries: []extend.PageEntry{{ID: "terms", Title: "Terms", Place: extend.PlacePublic}}}
	two := &pageExtension{fakeExtension: fakeExtension{name: "two"}, entries: []extend.PageEntry{{ID: "terms", Title: "Terms", Place: extend.PlacePublic}}}
	if _, err := loadExtensions([]extend.Extension{one, two}); err == nil || !strings.Contains(err.Error(), "terms") {
		t.Fatalf("err %v", err)
	}
}
