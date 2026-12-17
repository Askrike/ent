package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"go/ast"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

var memberRoutes = map[string]string{
	"GET /api/v1/sandboxes/{id}":                                       "rightView",
	"GET /api/v1/sandboxes/{id}/sessions":                              "rightView",
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/events":                 "rightView",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/read":                  "rightView",
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/prompt":                 "rightView",
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/images/{ref}":           "rightView",
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/messages":               "rightView",
	"GET /api/v1/sandboxes/{id}/vnc":                                   "rightView",
	"GET /api/v1/sandboxes/{id}/stats":                                 "rightView",
	"GET /api/v1/sandboxes/{id}/listening":                             "rightView",
	"POST /api/v1/sandboxes/{id}/start":                                "rightUse",
	"POST /api/v1/sandboxes/{id}/stop":                                 "rightUse",
	"POST /api/v1/sandboxes/{id}/restart":                              "rightUse",
	"POST /api/v1/sandboxes/{id}/exec":                                 "rightUse",
	"POST /api/v1/sandboxes/{id}/uploads":                              "rightUse",
	"GET /api/v1/sandboxes/{id}/uploads/{dir}/{name}":                  "rightUse",
	"GET /api/v1/sandboxes/{id}/commands":                              "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions":                             "rightUse",
	"GET /api/v1/sandboxes/{id}/folders":                               "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/resume":                "rightUse",
	"PUT /api/v1/sandboxes/{id}/sessions/{sid}/parent":                 "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/archive":               "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/restore":               "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/engine":                "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/keys":                  "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/model":                 "rightUse",
	"PUT /api/v1/sandboxes/{id}/sessions/{sid}/subagent-model":         "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/messages":              "rightUse",
	"DELETE /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}":      "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}/resend": "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/now":          "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}/now":    "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/input":                 "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/interrupt":             "rightUse",
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/stop":                  "rightUse",
	"GET /api/v1/sandboxes/{id}/connect":                               "rightUse",
	"GET /api/v1/sandboxes/{id}/terminal":                              "rightUse",
	"GET /api/v1/sandboxes/{id}/terminal/text":                         "rightUse",
	"GET /api/v1/sandboxes/{id}/memories":                              "rightUse",
	"POST /api/v1/sandboxes/{id}/ports":                                "rightUse",
	"DELETE /api/v1/sandboxes/{id}/ports/{port}":                       "rightUse",
	"POST /api/v1/sandboxes/{id}/ports/{port}/url":                     "rightUse",
	"GET /api/v1/sandboxes/{id}/ports/{port}/open":                     "rightUse",
	"POST /api/v1/sandboxes/{id}/terminals":                            "rightUse",
}

func sharedRightOf(handler ast.Expr) string {
	call, ok := handler.(*ast.CallExpr)
	if !ok {
		return ""
	}
	for _, arg := range call.Args {
		inner, ok := arg.(*ast.CallExpr)
		if !ok {
			continue
		}
		sel, ok := inner.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "sharedWith" || len(inner.Args) != 2 {
			continue
		}
		if right, ok := inner.Args[0].(*ast.Ident); ok {
			return right.Name
		}
		return "?"
	}
	return ""
}

func TestOnlyTheListedRoutesLetPeopleASandboxIsSharedWithIn(t *testing.T) {
	declared := declaredMemberRights(t)
	for pattern, right := range declared {
		if memberRoutes[pattern] != right {
			t.Errorf("%s lets people a sandbox is shared with in with %s; list it in memberRoutes only after deciding they should reach it", pattern, right)
		}
	}
	for pattern, right := range memberRoutes {
		if declared[pattern] != right {
			t.Errorf("memberRoutes expects %s to admit %s, but the route declares %q", pattern, right, declared[pattern])
		}
	}
	for _, ownerOnly := range []string{
		"DELETE /api/v1/sandboxes/{id}", "PATCH /api/v1/sandboxes/{id}", "POST /api/v1/sandboxes/{id}/fork", "POST /api/v1/sandboxes/{id}/move",
		"POST /api/v1/sandboxes/{id}/provision", "GET /api/v1/sandboxes/{id}/members", "PUT /api/v1/sandboxes/{id}/members",
		"DELETE /api/v1/sandboxes/{id}/members/{user}", "GET /api/v1/sandboxes/{id}/login-requests", "POST /api/v1/sandboxes/{id}/login-requests/{rid}/answer",
		"PUT /api/v1/sandboxes/{id}/sessions/{sid}/share", "DELETE /api/v1/sandboxes/{id}/sessions/{sid}", "DELETE /api/v1/sandboxes/{id}/memories",
	} {
		if _, ok := memberRoutes[ownerOnly]; ok {
			t.Errorf("%s must stay with the owner", ownerOnly)
		}
	}
}

func declaredMemberRights(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, r := range registeredRoutes(t) {
		if right := sharedRightOf(r.handler); right != "" {
			out[r.pattern] = right
		}
	}
	return out
}

type shareFixture struct {
	s          *Server
	carol, bob api.User
	carolToken string
	bobToken   string
}

func newShareFixture(t *testing.T) shareFixture {
	s := newTestServer(t)
	carol := addUser(t, s, "carol", false)
	bob := addUser(t, s, "bob", false)
	addSandbox(t, s, carol.ID, "sbcarol", "")
	return shareFixture{s: s, carol: carol, bob: bob, carolToken: userToken(t, s, carol), bobToken: userToken(t, s, bob)}
}

func sendJSON(s *Server, method, path, token string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, "https://ent.example.com"+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func (f shareFixture) share(t *testing.T, login string, role api.SandboxRole) {
	t.Helper()
	if rec := sendJSON(f.s, "PUT", "/api/v1/sandboxes/sbcarol/members", f.carolToken, api.ShareSandboxRequest{Login: login, Role: role}); rec.Code != http.StatusOK {
		t.Fatalf("share with %s as %s: %d %s", login, role, rec.Code, rec.Body)
	}
}

func refused(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusForbidden || rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), "sandbox not found")
}

func (f shareFixture) sweep(t *testing.T, admitted func(right string) bool) {
	t.Helper()
	for _, r := range registeredRoutes(t) {
		method, path, _ := strings.Cut(r.pattern, " ")
		if !strings.HasPrefix(path, "/api/v1/sandboxes/{id}") || r.pattern == "DELETE /api/v1/sandboxes/{id}/membership" {
			continue
		}
		path = strings.Replace(path, "{id}", "sbcarol", 1)
		path = pathWildcard.ReplaceAllString(path, "x")
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		req := httptest.NewRequest(method, "https://ent.example.com"+path, strings.NewReader("{}")).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+f.bobToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(rec, req)
		cancel()
		want := admitted(memberRoutes[r.pattern])
		if got := !refused(rec); got != want {
			t.Errorf("%s: admitted=%v, want %v (%d %s)", r.pattern, got, want, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
	}
	if sb, err := f.s.store.Sandbox(t.Context(), "sbcarol"); err != nil || sb.UserID != f.carol.ID || sb.Name != "nsbcarol" {
		t.Fatalf("carol's sandbox changed: %+v %v", sb, err)
	}
}

func TestSharingWithViewUseAndRevokeAcrossEveryRoute(t *testing.T) {
	f := newShareFixture(t)
	f.sweep(t, func(string) bool { return false })
	f.share(t, "bob", api.RoleView)
	f.sweep(t, func(right string) bool { return right == "rightView" })
	f.share(t, "bob", api.RoleUse)
	f.sweep(t, func(right string) bool { return right == "rightView" || right == "rightUse" })
	if rec := call(f.s, "DELETE", "/api/v1/sandboxes/sbcarol/members/bob", f.carolToken); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	f.sweep(t, func(string) bool { return false })
}

func TestSharedSandboxesAreListedForTheirRecipient(t *testing.T) {
	f := newShareFixture(t)
	addSandbox(t, f.s, f.bob.ID, "sbbob", "")
	f.share(t, "bob", api.RoleUse)
	list := func(query string) map[string]api.Sandbox {
		rec := call(f.s, "GET", "/api/v1/sandboxes"+query, f.bobToken)
		var out []api.Sandbox
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v %s", query, err, rec.Body)
		}
		byID := map[string]api.Sandbox{}
		for _, sb := range out {
			byID[sb.ID] = sb
		}
		return byID
	}
	all := list("")
	if all["sbcarol"].Access != api.RoleUse || all["sbbob"].Access != "" || len(all) != 2 {
		t.Fatalf("bob's list: %+v", all)
	}
	if mine := list("?scope=mine"); len(mine) != 1 || mine["sbbob"].ID == "" {
		t.Fatalf("scope=mine: %+v", mine)
	}
	if shared := list("?scope=shared"); len(shared) != 1 || shared["sbcarol"].Access != api.RoleUse {
		t.Fatalf("scope=shared: %+v", shared)
	}
	rec := call(f.s, "GET", "/api/v1/sandboxes/sbcarol", f.bobToken)
	var sb api.Sandbox
	json.Unmarshal(rec.Body.Bytes(), &sb)
	if sb.Access != api.RoleUse {
		t.Fatalf("bob's view of carol's sandbox: %d %+v", rec.Code, sb)
	}
	rec = call(f.s, "GET", "/api/v1/sandboxes/sbcarol", f.carolToken)
	sb = api.Sandbox{}
	json.Unmarshal(rec.Body.Bytes(), &sb)
	if sb.Access != "" {
		t.Fatalf("the owner sees access %q", sb.Access)
	}
	if rec := call(f.s, "DELETE", "/api/v1/sandboxes/sbcarol/membership", f.bobToken); rec.Code != http.StatusNoContent {
		t.Fatalf("leave: %d %s", rec.Code, rec.Body)
	}
	if all := list(""); len(all) != 1 {
		t.Fatalf("after leaving: %+v", all)
	}
}

func TestOnlyTheOwnerOrAnAdminManagesSharing(t *testing.T) {
	f := newShareFixture(t)
	dave := addUser(t, f.s, "dave", false)
	admin := addUser(t, f.s, "root", true)
	f.share(t, "bob", api.RoleUse)
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/v1/sandboxes/sbcarol/members", nil},
		{"PUT", "/api/v1/sandboxes/sbcarol/members", api.ShareSandboxRequest{Login: "dave", Role: api.RoleUse}},
		{"DELETE", "/api/v1/sandboxes/sbcarol/members/bob", nil},
	} {
		if rec := sendJSON(f.s, tc.method, tc.path, f.bobToken, tc.body); !refused(rec) {
			t.Errorf("bob %s %s: %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	if role, _ := f.s.store.SandboxMemberRole(t.Context(), "sbcarol", dave.ID); role != "" {
		t.Fatalf("bob shared carol's sandbox with dave as %q", role)
	}
	for login, want := range map[string]int{"nobody": http.StatusNotFound, "carol": http.StatusBadRequest, "": http.StatusBadRequest} {
		if rec := sendJSON(f.s, "PUT", "/api/v1/sandboxes/sbcarol/members", f.carolToken, api.ShareSandboxRequest{Login: login, Role: api.RoleView}); rec.Code != want {
			t.Errorf("share with %q: %d, want %d", login, rec.Code, want)
		}
	}
	if rec := sendJSON(f.s, "PUT", "/api/v1/sandboxes/sbcarol/members", f.carolToken, api.ShareSandboxRequest{Login: "dave", Role: "admin"}); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown role: %d", rec.Code)
	}
	adminToken := userToken(t, f.s, admin)
	if rec := sendJSON(f.s, "PUT", "/api/v1/sandboxes/sbcarol/members", adminToken, api.ShareSandboxRequest{Login: "dave", Role: api.RoleView}); rec.Code != http.StatusOK {
		t.Fatalf("admin share: %d %s", rec.Code, rec.Body)
	}
	rec := call(f.s, "GET", "/api/v1/sandboxes/sbcarol/members", f.carolToken)
	var members []api.SandboxMember
	json.Unmarshal(rec.Body.Bytes(), &members)
	if len(members) != 2 || members[0].Login != "bob" || members[0].Role != api.RoleUse || members[1].Login != "dave" || members[1].Role != api.RoleView {
		t.Fatalf("members: %+v", members)
	}
}

func TestSandboxTokensAndSuspendedOwnersGetNoSharedAccess(t *testing.T) {
	f := newShareFixture(t)
	bobs := addSandbox(t, f.s, f.bob.ID, "sbbob", "")
	f.share(t, "bob", api.RoleUse)
	sandboxToken, err := f.s.sandboxToken(t.Context(), bobs)
	if err != nil {
		t.Fatal(err)
	}
	if rec := call(f.s, "GET", "/api/v1/sandboxes/sbcarol", sandboxToken); !refused(rec) {
		t.Fatalf("bob's sandbox token reached carol's sandbox: %d", rec.Code)
	}
	if rec := call(f.s, "GET", "/api/v1/sandboxes/sbcarol", f.bobToken); rec.Code != http.StatusOK {
		t.Fatalf("bob: %d", rec.Code)
	}
	if err := f.s.store.SuspendUser(t.Context(), f.carol.ID, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if rec := call(f.s, "GET", "/api/v1/sandboxes/sbcarol", f.bobToken); !refused(rec) {
		t.Fatalf("bob reached a suspended owner's sandbox: %d", rec.Code)
	}
}

func TestRevokingEndsOpenStreamsAtOnce(t *testing.T) {
	f := newShareFixture(t)
	f.share(t, "bob", api.RoleUse)
	admitted := make(chan struct{})
	ended := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stream/{id}", f.s.sandboxAuth(f.s.sharedWith(rightView, func(w http.ResponseWriter, r *http.Request) {
		if _, ok := f.s.lookupSandbox(w, r); !ok {
			return
		}
		close(admitted)
		<-r.Context().Done()
		close(ended)
	})))
	req := httptest.NewRequest("GET", "https://ent.example.com/stream/sbcarol", nil)
	req.Header.Set("Authorization", "Bearer "+f.bobToken)
	go mux.ServeHTTP(httptest.NewRecorder(), req)
	select {
	case <-admitted:
	case <-time.After(5 * time.Second):
		t.Fatal("bob's stream was not admitted")
	}
	f.share(t, "bob", api.RoleUse)
	select {
	case <-ended:
		t.Fatal("sharing again with the same role ended the stream")
	case <-time.After(100 * time.Millisecond):
	}
	f.share(t, "bob", api.RoleView)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("lowering bob to view left his stream open")
	}
}

func TestMembersGetShortPreviewLinks(t *testing.T) {
	ctx := context.WithValue(t.Context(), memberGrantKey{}, &memberGrant{have: rightUse})
	if got := previewLinkTTLFor(ctx); got != sharedPreviewLinkTTL {
		t.Fatalf("member preview TTL %v", got)
	}
	if got := previewLinkTTLFor(t.Context()); got != previewLinkTTL {
		t.Fatalf("owner preview TTL %v", got)
	}
}

func rfbClientBytes() (input, want []byte) {
	var in, out bytes.Buffer
	in.WriteString("RFB 003.008\n")
	out.WriteString("RFB 003.008\n")
	in.WriteByte(1)
	out.WriteByte(1)
	in.WriteByte(0)
	out.WriteByte(1)
	encodings := []byte{2, 0, 0, 2, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0x21}
	in.Write(encodings)
	out.Write(encodings)
	request := []byte{3, 0, 0, 0, 0, 0, 7, 128, 4, 56}
	in.Write(request)
	out.Write(request)
	in.Write([]byte{4, 1, 0, 0, 0, 0, 0, 'a'})
	in.Write([]byte{5, 1, 0, 10, 0, 10})
	cut := make([]byte, 8)
	cut[0] = 6
	binary.BigEndian.PutUint32(cut[4:], 5)
	in.Write(cut)
	in.WriteString("hello")
	resize := make([]byte, 8+16)
	resize[0], resize[6] = 251, 1
	in.Write(resize)
	fence := []byte{248, 0, 0, 0, 0, 0, 0, 1, 2, 'x', 'y'}
	in.Write(fence)
	out.Write(fence)
	in.Write(request)
	out.Write(request)
	return in.Bytes(), out.Bytes()
}

type rwc struct {
	io.Reader
	io.Writer
}

func (rwc) Close() error { return nil }

func TestViewOnlyDesktopDropsInputAndKeepsOthersConnected(t *testing.T) {
	input, want := rfbClientBytes()
	got, err := io.ReadAll(newViewOnlyRFB(rwc{Reader: bytes.NewReader(input), Writer: io.Discard}))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("forwarded\n%v\nwant\n%v", got, want)
	}
	hostile := append([]byte("RFB 003.008\n\x01\x00"), 7, 0, 0, 0)
	if _, err := io.ReadAll(newViewOnlyRFB(rwc{Reader: bytes.NewReader(hostile), Writer: io.Discard})); err != errViewOnlyRFB {
		t.Fatalf("unknown message: %v", err)
	}
	vncAuth := []byte("RFB 003.008\n\x02")
	if _, err := io.ReadAll(newViewOnlyRFB(rwc{Reader: bytes.NewReader(vncAuth), Writer: io.Discard})); err != errViewOnlyRFB {
		t.Fatalf("VNC authentication: %v", err)
	}
}

func TestDeletingASharedSandboxTellsItsMembers(t *testing.T) {
	f := newShareFixture(t)
	f.share(t, "bob", api.RoleView)
	events := f.s.events.Subscribe()
	defer f.s.events.Unsubscribe(events)
	if rec := call(f.s, "DELETE", "/api/v1/sandboxes/sbcarol", f.carolToken); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type == "sandbox.deleted" && e.Deleted == "sbcarol" && e.UserID == f.bob.ID {
				return
			}
		case <-deadline:
			t.Fatal("bob was not told that carol deleted the sandbox shared with him")
		}
	}
}

func TestSharingWithASuspendedPersonLooksLikeAnUnknownLoginToMembers(t *testing.T) {
	f := newShareFixture(t)
	dave := addUser(t, f.s, "dave", false)
	admin := addUser(t, f.s, "root", true)
	if err := f.s.store.SuspendUser(t.Context(), dave.ID, "spam", time.Now()); err != nil {
		t.Fatal(err)
	}
	unknown := sendJSON(f.s, "PUT", "/api/v1/sandboxes/sbcarol/members", f.carolToken, api.ShareSandboxRequest{Login: "nobody", Role: api.RoleView})
	suspended := sendJSON(f.s, "PUT", "/api/v1/sandboxes/sbcarol/members", f.carolToken, api.ShareSandboxRequest{Login: "dave", Role: api.RoleView})
	if suspended.Code != unknown.Code || strings.Contains(suspended.Body.String(), "suspend") || strings.ReplaceAll(suspended.Body.String(), "dave", "nobody") != unknown.Body.String() {
		t.Fatalf("member learns dave is suspended: %d %s, unknown login: %d %s", suspended.Code, suspended.Body, unknown.Code, unknown.Body)
	}
	if rec := sendJSON(f.s, "PUT", "/api/v1/sandboxes/sbcarol/members", userToken(t, f.s, admin), api.ShareSandboxRequest{Login: "dave", Role: api.RoleView}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "suspended") {
		t.Fatalf("admin share with suspended dave: %d %s", rec.Code, rec.Body)
	}
}

func TestAnAdminSharingSomeoneElsesSandboxIsAuditedByLogin(t *testing.T) {
	f := newShareFixture(t)
	addUser(t, f.s, "dave", false)
	adminToken := userToken(t, f.s, addUser(t, f.s, "root", true))
	if rec := sendJSON(f.s, "PUT", "/api/v1/sandboxes/sbcarol/members", adminToken, api.ShareSandboxRequest{Login: "dave", Role: api.RoleView}); rec.Code != http.StatusOK {
		t.Fatalf("admin share: %d %s", rec.Code, rec.Body)
	}
	if rec := call(f.s, "DELETE", "/api/v1/sandboxes/sbcarol/members/dave", adminToken); rec.Code != http.StatusNoContent {
		t.Fatalf("admin unshare: %d %s", rec.Code, rec.Body)
	}
	entries, err := f.s.store.Audit(t.Context(), store.AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	with := map[string]any{}
	for _, e := range entries {
		with[e.Action] = e.Details["with"]
	}
	if with["sandbox.share"] != "dave" || with["sandbox.unshare"] != "dave" {
		t.Fatalf("audit names: %+v", entries)
	}
}
