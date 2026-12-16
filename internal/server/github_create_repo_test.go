package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestManifestAsksForRepositoryAdministration(t *testing.T) {
	if githubAppPermissions["administration"] != "write" {
		t.Fatalf("the manifest must ask for administration write so gh repo create works: %v", githubAppPermissions)
	}
}

func TestMissingGitHubPermissions(t *testing.T) {
	got := missingGitHubPermissions(
		map[string]string{"administration": "write", "contents": "write", "metadata": "read"},
		map[string]string{"contents": "read", "metadata": "write"},
	)
	want := []string{"administration (write)", "contents (write)"}
	if !slices.Equal(got, want) {
		t.Fatalf("missing = %v, want %v", got, want)
	}
}

func TestOrganizationTokenPicksUpANewlyCreatedRepository(t *testing.T) {
	s := newTestServer(t)
	var mu sync.Mutex
	repos := []githubRepo{{ID: 1, FullName: "acme/old"}}
	repos[0].Permissions.Push = true
	var minted [][]int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/user/installations":
			json.NewEncoder(w).Encode(map[string]any{"installations": []githubInstallation{{ID: 8, Account: githubAccount{Login: "acme", ID: 500, Type: "Organization"}}}})
		case r.URL.Path == "/user/installations/8/repositories":
			json.NewEncoder(w).Encode(map[string]any{"repositories": repos})
		case r.URL.Path == "/app/installations/8/access_tokens":
			var body struct {
				IDs []int64 `json:"repository_ids"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			minted = append(minted, body.IDs)
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{"token": "inst-8", "expires_at": time.Now().Add(time.Hour)})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	oldAPI := githubAPI
	githubAPI = srv.URL
	t.Cleanup(func() { githubAPI = oldAPI })
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	s.store.SetSettingJSON(t.Context(), "github", githubApp{AppID: 1, Slug: "ent-test", ClientID: "cid", PEM: string(pemKey), OwnerID: 11})
	user := addUser(t, s, "bob", false)
	if err := s.saveGitHubUserToken(t.Context(), user.ID, githubUserToken{Token: "tok-bob"}); err != nil {
		t.Fatal(err)
	}

	if _, _, _, err := s.githubToken(t.Context(), user, "acme", "old"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	created := githubRepo{ID: 2, FullName: "acme/new"}
	created.Permissions.Push = true
	repos = append(repos, created)
	mu.Unlock()
	if _, _, _, err := s.githubToken(t.Context(), user, "acme", "new"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(minted) != 2 || !slices.Contains(minted[1], 2) {
		t.Fatalf("the new repository was not in a fresh token: %v", minted)
	}
}
