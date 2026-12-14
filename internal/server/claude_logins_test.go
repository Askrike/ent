package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func metaRaw(t *testing.T, s *Server, method, path, sandbox string, body any) (int, []byte) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	for k, v := range metaHeaders(sandbox) {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func TestGeneratedPasswordsAreStrongAndFollowThePolicy(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		p := generatePassword(defaultPasswordLength, true)
		if len(p) != defaultPasswordLength || seen[p] {
			t.Fatalf("password %q is short or repeated", p)
		}
		seen[p] = true
		for _, class := range []string{passwordLower, passwordUpper, passwordDigits, passwordSymbols} {
			if !strings.ContainsAny(p, class) {
				t.Fatalf("password %q lacks one of %q", p, class)
			}
		}
	}
	plain := generatePassword(12, false)
	if len(plain) != 12 || strings.ContainsAny(plain, passwordSymbols) {
		t.Fatalf("noSymbols password %q", plain)
	}
	for asked, ok := range map[int]bool{0: true, 7: false, 8: true, 128: true, 129: false} {
		if _, err := passwordLength(asked); (err == nil) != ok {
			t.Fatalf("passwordLength(%d): %v", asked, err)
		}
	}
}

func TestClaudeCreatesALoginWithoutEverSeeingItsPassword(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)
	addSandbox(t, s, alice.ID, "sba", "")
	addSandbox(t, s, alice.ID, "sbb", "")
	addSandbox(t, s, bob.ID, "sbbob", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	code, body := metaRaw(t, s, "POST", "/api/v1/meta/logins/generate", "sba", api.ClaudeLoginGenerate{Site: "https://www.Example.test/signup", Username: "claude@example.test", Label: "Test shop", PasswordLength: 30})
	if code != http.StatusCreated {
		t.Fatalf("generate: %d %s", code, body)
	}
	var created api.ClaudeLoginResult
	json.Unmarshal(body, &created)
	if created.Site != "example.test" || created.PasswordLength != 30 || fieldNames(created.Fields) != "username, password" {
		t.Fatalf("created %+v", created)
	}

	var secret api.SavedLoginSecret
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+created.ID+"/password", metaHeaders("sba"), nil, &secret); code != 200 || len(secret.Value) != 30 {
		t.Fatalf("fill_secret password: %d %q", code, secret.Value)
	}
	if bytes.Contains(body, []byte(secret.Value)) {
		t.Fatal("the generate response contains the password")
	}
	_, listed := metaRaw(t, s, "GET", "/api/v1/meta/logins", "sba", nil)
	if bytes.Contains(listed, []byte(secret.Value)) || !bytes.Contains(listed, []byte(created.ID)) {
		t.Fatalf("meta list %s", listed)
	}
	for _, l := range s.storedLogins(t.Context(), alice.ID) {
		if bytes.Contains(l.Sealed, []byte(secret.Value)) {
			t.Fatal("the password is stored in the clear")
		}
	}
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+created.ID+"/password", metaHeaders("sbb"), nil, nil); code != http.StatusNotFound {
		t.Fatalf("a sandbox it was not granted to read it: %d", code)
	}
	if logins := s.storedLogins(t.Context(), bob.ID); len(logins) != 0 {
		t.Fatalf("bob got %+v", logins)
	}

	var mine []api.SavedLogin
	doJSON(t, s, "GET", "/api/v1/logins", user, nil, &mine)
	if len(mine) != 1 || mine[0].CreatedBy == nil || mine[0].CreatedBy.SandboxID != "sba" || mine[0].CreatedBy.SandboxName != "nsba" || !mine[0].CreatedBy.Generated || mine[0].CreatedBy.At.IsZero() {
		t.Fatalf("dashboard list %+v", mine)
	}
	if mine[0].Label != "Test shop" || mine[0].Username != "claude@example.test" || strings.Join(mine[0].Sandboxes, ",") != "sba" {
		t.Fatalf("dashboard list %+v", mine[0])
	}

	code, again := metaRaw(t, s, "POST", "/api/v1/meta/logins/generate", "sba", api.ClaudeLoginGenerate{Site: "example.test", Username: "claude@example.test", NoSymbols: true})
	var retried api.ClaudeLoginResult
	json.Unmarshal(again, &retried)
	if code != http.StatusCreated || retried.ID != created.ID || !retried.Updated {
		t.Fatalf("retry with noSymbols: %d %s", code, again)
	}
	var second api.SavedLoginSecret
	doJSON(t, s, "GET", "/api/v1/meta/logins/"+created.ID+"/password", metaHeaders("sba"), nil, &second)
	if second.Value == secret.Value || strings.ContainsAny(second.Value, passwordSymbols) || len(second.Value) != defaultPasswordLength {
		t.Fatalf("retried password %q", second.Value)
	}
	if n := len(s.storedLogins(t.Context(), alice.ID)); n != 1 {
		t.Fatalf("retry made %d logins", n)
	}
}

func TestClaudeSavesValuesASiteShowedIt(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sba", "")

	code, body := metaRaw(t, s, "POST", "/api/v1/meta/logins", "sba", api.ClaudeLoginSave{Site: "api.example.test", Username: "claude@example.test", Fields: map[string]string{"API key": "sk-test-123", "recovery_codes": "aaaa-bbbb\ncccc-dddd"}})
	if code != http.StatusCreated {
		t.Fatalf("save: %d %s", code, body)
	}
	if bytes.Contains(body, []byte("sk-test-123")) || bytes.Contains(body, []byte("aaaa-bbbb")) {
		t.Fatalf("the save response echoes a value: %s", body)
	}
	var saved api.ClaudeLoginResult
	json.Unmarshal(body, &saved)
	if fieldNames(saved.Fields) != "username, api_key, recovery_codes" {
		t.Fatalf("fields %+v", saved.Fields)
	}
	var key api.SavedLoginSecret
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+saved.ID+"/api_key", metaHeaders("sba"), nil, &key); code != 200 || key.Value != "sk-test-123" || key.Kind != api.FieldSecret {
		t.Fatalf("api key: %d %+v", code, key)
	}
	logins := s.storedLogins(t.Context(), alice.ID)
	if len(logins) != 1 || logins[0].CreatedBy == nil || logins[0].CreatedBy.Generated {
		t.Fatalf("stored %+v", logins)
	}

	for name, in := range map[string]api.ClaudeLoginSave{
		"no fields":     {Site: "x.test", Username: "u"},
		"no site":       {Fields: map[string]string{"api_key": "k"}},
		"huge value":    {Site: "x.test", Fields: map[string]string{"api_key": strings.Repeat("k", maxLoginValue+1)}},
		"empty value":   {Site: "x.test", Fields: map[string]string{"api_key": ""}},
		"long username": {Site: "x.test", Username: strings.Repeat("u", maxLoginUsername+1), Fields: map[string]string{"api_key": "k"}},
	} {
		if code, body := metaRaw(t, s, "POST", "/api/v1/meta/logins", "sba", in); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, code, body)
		}
	}
	if code, _ := metaRaw(t, s, "POST", "/api/v1/meta/logins/generate", "sba", api.ClaudeLoginGenerate{Site: "x.test", Username: "u", Fields: map[string]string{"password": "mine"}}); code != http.StatusBadRequest {
		t.Fatalf("generate took a given password: %d", code)
	}
}

func TestClaudeMayCreateOnlySoManyLogins(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sba", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}
	doJSON(t, s, "POST", "/api/v1/logins", user, api.SavedLoginCreate{Site: "own.test", Username: "me", Password: "pw"}, nil)

	for i := range maxClaudeLogins {
		if code, body := metaRaw(t, s, "POST", "/api/v1/meta/logins/generate", "sba", api.ClaudeLoginGenerate{Site: fmt.Sprintf("site%d.test", i), Username: "claude"}); code != http.StatusCreated {
			t.Fatalf("login %d: %d %s", i, code, body)
		}
	}
	if code, _ := metaRaw(t, s, "POST", "/api/v1/meta/logins/generate", "sba", api.ClaudeLoginGenerate{Site: "one-more.test", Username: "claude"}); code != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d", code)
	}
	if code, _ := metaRaw(t, s, "POST", "/api/v1/meta/logins/generate", "sba", api.ClaudeLoginGenerate{Site: "site3.test", Username: "claude"}); code != http.StatusCreated {
		t.Fatalf("a new password for an existing login is refused at the limit: %d", code)
	}
	if n := len(s.storedLogins(t.Context(), alice.ID)); n != maxClaudeLogins+1 {
		t.Fatalf("stored %d logins", n)
	}
}

func TestOnlyTheDashboardRevealsALoginsValues(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)
	addSandbox(t, s, alice.ID, "sba", "")
	_, body := metaRaw(t, s, "POST", "/api/v1/meta/logins/generate", "sba", api.ClaudeLoginGenerate{Site: "example.test", Username: "claude"})
	var created api.ClaudeLoginResult
	json.Unmarshal(body, &created)
	var typed api.SavedLoginSecret
	doJSON(t, s, "GET", "/api/v1/meta/logins/"+created.ID+"/password", metaHeaders("sba"), nil, &typed)

	path := "/api/v1/logins/" + created.ID + "/reveal"
	browser := map[string]string{"Cookie": sessionFor(t, s, alice).String()}
	var shown api.SavedLoginSecret
	if code := doJSON(t, s, "POST", path, browser, api.SavedLoginReveal{Field: "password"}, &shown); code != 200 || shown.Value != typed.Value {
		t.Fatalf("reveal in the dashboard: %d", code)
	}
	if code := doJSON(t, s, "POST", path, map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}, api.SavedLoginReveal{Field: "password"}, nil); code != http.StatusForbidden {
		t.Fatalf("an API token revealed it: %d", code)
	}
	if code := doJSON(t, s, "POST", path, map[string]string{"Cookie": sessionFor(t, s, bob).String()}, api.SavedLoginReveal{Field: "password"}, nil); code != http.StatusNotFound {
		t.Fatalf("another user revealed it: %d", code)
	}
}
