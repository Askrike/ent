package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func metaGitHubUserToken(t *testing.T, s *Server, sandbox string) githubTokenView {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/v1/meta/github-user-token", nil)
	req.Header.Set("Authorization", "Bearer nodetoken")
	req.Header.Set(api.HeaderSandbox, sandbox)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("github-user-token: %d %s", rec.Code, rec.Body)
	}
	var out githubTokenView
	json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

type githubTokenView struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	Account   string    `json:"account"`
}

func addMetaNode(t *testing.T, s *Server) {
	t.Helper()
	if err := s.store.CreateNode(t.Context(), api.Node{ID: "node", Name: "w1", CreatedAt: time.Now()}, hashToken("nodetoken")); err != nil {
		t.Fatal(err)
	}
}

func TestSandboxCLIGetsTheOwnersUserAccessToken(t *testing.T) {
	s := newTestServer(t)
	newFakeGitHub(t)
	withGitHubApp(t, s)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sbalice", "")
	expires := time.Now().Add(8 * time.Hour).UTC().Truncate(time.Second)
	s.saveGitHubUserToken(t.Context(), alice.ID, githubUserToken{Token: "ghu-alice", ExpiresAt: expires, Refresh: "ref", RefreshExpires: time.Now().Add(time.Hour)})

	got := metaGitHubUserToken(t, s, "sbalice")
	if got.Token != "ghu-alice" || got.Account != "alice" || !got.ExpiresAt.Equal(expires) {
		t.Fatalf("got %+v", got)
	}

	s.saveGitHubUserToken(t.Context(), alice.ID, githubUserToken{Token: "ghu-alice", ExpiresAt: time.Now().Add(api.GitHubUserTokenRotationLead - time.Minute), Refresh: "ref", RefreshExpires: time.Now().Add(time.Hour)})
	rotated := metaGitHubUserToken(t, s, "sbalice")
	if rotated.Token == "ghu-alice" || time.Until(rotated.ExpiresAt) < 7*time.Hour {
		t.Fatalf("a token about to expire was not rotated: %+v", rotated)
	}
	var stored githubUserToken
	s.store.SettingJSON(t.Context(), store.UserSettingKey(alice.ID, "github_user"), &stored)
	if stored.Token != rotated.Token {
		t.Fatalf("the rotated token was not saved: %q", stored.Token)
	}
}

func TestSandboxCLIFallsBackToAnInstallationTokenWithoutAUserToken(t *testing.T) {
	s := newTestServer(t)
	newFakeGitHub(t)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	s.store.SetSettingJSON(t.Context(), "github", githubApp{AppID: 1, Slug: "bat-test", ClientID: "cid", PEM: string(pemKey), OwnerID: 11, LegacyInstallationID: 7})
	addMetaNode(t, s)
	admin := addUser(t, s, "", true)
	s.store.RebindUser(t.Context(), admin.ID, "")
	addSandbox(t, s, admin.ID, "sbadmin", "")

	if got := metaGitHubUserToken(t, s, "sbadmin"); got.Token != "inst-7" {
		t.Fatalf("got %+v", got)
	}
}
