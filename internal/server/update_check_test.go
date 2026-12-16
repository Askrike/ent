package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/release"
	"github.com/Askrike/ent/internal/serverupdate"
	"github.com/Askrike/ent/internal/version"
)

func publishBuild(t *testing.T, dir, seed, ver, commit string, commitTime int64) {
	t.Helper()
	data, err := json.Marshal(serverupdate.Manifest{Version: ver, Commit: commit, CommitTime: commitTime, Dist: []serverupdate.File{{Name: "ent-linux-amd64", SHA256: strings.Repeat("ab", 32), Size: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	priv, err := release.ParsePrivateKey(seed)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, serverupdate.ManifestName), data, 0o644)
	os.WriteFile(filepath.Join(dir, serverupdate.ManifestName+".sig"), release.Sign(priv, serverupdate.ManifestName, ver, data), 0o644)
}

func TestAdminsHearOfANewerBuildOnce(t *testing.T) {
	seed, pub, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(srv.Close)
	running := time.Unix(1_000_000, 0)
	oldVersion, oldBuild := version.Version, runningBuild
	version.Version = "v0.1.0-1-g1111111"
	runningBuild = func() (string, time.Time, bool) { return "1111111aaaa", running, true }
	t.Cleanup(func() { version.Version, runningBuild = oldVersion, oldBuild })

	s := newTestServer(t)
	s.cfg.UpdateChannel, s.cfg.UpdateFrom, s.cfg.UpdatePublicKey = "edge", srv.URL, pub
	admin := addUser(t, s, "boss", true)
	member := addUser(t, s, "alice", false)

	publishBuild(t, dir, seed, "v0.1.0-2-g2222222", "2222222bbbb", running.Unix()+60)
	res := call(s, "GET", "/api/v1/admin/update?check=1", userToken(t, s, admin))
	got := decode[api.ServerUpdate](t, res)
	if res.Code != http.StatusOK || !got.Available || got.Latest != "v0.1.0-2-g2222222" || got.Channel != "edge" || got.Current != "v0.1.0-1-g1111111" || got.CheckedAt == nil {
		t.Fatalf("newer build: %d %+v", res.Code, got)
	}
	var st updateState
	s.store.SettingJSON(t.Context(), updateSettingKey, &st)
	if st.NotifiedCommit != "2222222bbbb" {
		t.Fatalf("admins were not told: %+v", st)
	}
	overview := decode[api.AdminOverview](t, call(s, "GET", "/api/v1/admin/overview", userToken(t, s, admin)))
	if overview.Update == nil || !overview.Update.Available {
		t.Fatalf("overview %+v", overview.Update)
	}
	if got := call(s, "GET", "/api/v1/admin/update", userToken(t, s, member)); got.Code != http.StatusForbidden {
		t.Fatalf("a member saw the update state: %d", got.Code)
	}
	if got := call(s, "POST", "/api/v1/admin/update/install", userToken(t, s, admin)); got.Code != http.StatusConflict {
		t.Fatalf("installing without the timer: %d %s", got.Code, got.Body.String())
	}

	publishBuild(t, dir, seed, "v0.1.0-0-g0000000", "0000000cccc", running.Unix()-60)
	if got := decode[api.ServerUpdate](t, call(s, "GET", "/api/v1/admin/update?check=1", userToken(t, s, admin))); got.Available {
		t.Fatalf("an older build was offered: %+v", got)
	}
	publishBuild(t, dir, seed, "v0.1.0-1-g1111111", "1111111aaaa", running.Unix())
	if got := decode[api.ServerUpdate](t, call(s, "GET", "/api/v1/admin/update?check=1", userToken(t, s, admin))); got.Available {
		t.Fatalf("the running build was offered: %+v", got)
	}

	os.WriteFile(filepath.Join(dir, serverupdate.ManifestName+".sig"), []byte("forged"), 0o644)
	if got := decode[api.ServerUpdate](t, call(s, "GET", "/api/v1/admin/update?check=1", userToken(t, s, admin))); got.Available || got.Error == "" {
		t.Fatalf("a badly signed manifest was trusted: %+v", got)
	}
}

func TestServersWithoutAKeyOrOnDevBuildsDoNotCheck(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "boss", true)
	s.cfg.UpdatePublicKey = ""
	if got := call(s, "GET", "/api/v1/admin/update", userToken(t, s, admin)); got.Code != http.StatusNotFound {
		t.Fatalf("dev build without a key: %d", got.Code)
	}
	if overview := decode[api.AdminOverview](t, call(s, "GET", "/api/v1/admin/overview", userToken(t, s, admin))); overview.Update != nil {
		t.Fatalf("overview %+v", overview.Update)
	}
}

func TestUpdateCommandFitsHowTheServerRuns(t *testing.T) {
	for _, c := range []struct{ method, channel, want string }{
		{"manual", "stable", "sudo ent server update"},
		{"manual", "edge", "sudo ent server update --channel edge"},
		{"docker", "stable", "curl -fsSL https://raw.githubusercontent.com/Askrike/ent/main/deploy/install-server.sh | sudo sh -s -- ent.example.com"},
		{"timer", "edge", ""},
	} {
		if got := updateCommand(c.method, c.channel, "https://ent.example.com"); got != c.want {
			t.Errorf("%s %s: %q", c.method, c.channel, got)
		}
	}
}
