package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

func TestLogoutRevokesOnlyItsOwnLoginToken(t *testing.T) {
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tokens":
			json.NewEncoder(w).Encode([]api.APIToken{
				{ID: "script", Name: "deploy script", Prefix: "ent_script"},
				{ID: "other", Name: "CLI on laptop", Prefix: "ent_aaaaaa"},
				{ID: "mine", Name: "CLI on desktop", Prefix: "ent_bbbbbb"},
			})
		case r.Method == http.MethodDelete:
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	revokeLoginToken(context.Background(), client.Config{URL: srv.URL, Token: "ent_bbbbbb0123456789"})
	if len(deleted) != 1 || deleted[0] != "/api/v1/tokens/mine" {
		t.Fatalf("deleted %v, want only the token this CLI logged in with", deleted)
	}

	deleted = nil
	kept := revokeLoginToken(context.Background(), client.Config{URL: srv.URL, Token: "ent_script0123456789"})
	if kept.ID != "script" || kept.Name != "deploy script" {
		t.Fatalf("kept = %+v, want the hand-made token's name so logout can say it still works", kept)
	}
	if len(deleted) != 0 {
		t.Fatalf("a token made by hand was revoked: %v", deleted)
	}
}

func TestServerOriginDropsTheDashboardPath(t *testing.T) {
	for in, want := range map[string]string{
		"https://ent.example.com/sessions":          "https://ent.example.com",
		"https://ent.example.com/sandboxes/x?tab=a": "https://ent.example.com",
		"https://ent.example.com":                   "https://ent.example.com",
	} {
		if got := serverOrigin(in); got != want {
			t.Errorf("serverOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}
