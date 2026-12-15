package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestLoginsRecordAccountsThatSignInWithAProvider(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sba", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	var made api.SavedLogin
	if code := doJSON(t, s, "POST", "/api/v1/logins", user, api.SavedLoginCreate{Site: "linear.app", Via: "google", Username: "karl@gmail.test", Sandboxes: []string{"sba"}}, &made); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	if made.Via != "google.com" || made.Username != "karl@gmail.test" || fieldNames(made.Fields) != "username" {
		t.Fatalf("created %+v", made)
	}

	code, body := metaRaw(t, s, "POST", "/api/v1/meta/logins", "sba", api.ClaudeLoginSave{Site: "clickup.com", Username: "karl@gmail.test", Via: "google.com"})
	if code != http.StatusCreated {
		t.Fatalf("Claude save: %d %s", code, body)
	}
	var grants []struct {
		Site    string `json:"site"`
		Via     string `json:"via"`
		Account string `json:"account"`
	}
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins", metaHeaders("sba"), nil, &grants); code != 200 || len(grants) != 2 {
		t.Fatalf("grants: %d %+v", code, grants)
	}
	for _, g := range grants {
		if g.Via != "google.com" || g.Account != "karl@gmail.test" {
			t.Fatalf("grant %+v", g)
		}
	}

	for name, in := range map[string]api.ClaudeLoginSave{
		"unknown provider": {Site: "x.test", Username: "u", Via: "myspace.com"},
		"no account":       {Site: "x.test", Via: "github.com"},
		"own provider":     {Site: "google.com", Username: "u", Via: "google.com"},
		"fields with via":  {Site: "x.test", Username: "u", Via: "github.com", Fields: map[string]string{"api_key": "k"}},
	} {
		if code, body := metaRaw(t, s, "POST", "/api/v1/meta/logins", "sba", in); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, code, body)
		}
	}
	var listed []api.SavedLogin
	doJSON(t, s, "GET", "/api/v1/logins", user, nil, &listed)
	raw, _ := json.Marshal(listed)
	if len(listed) != 2 {
		t.Fatalf("listed %s", raw)
	}
}
