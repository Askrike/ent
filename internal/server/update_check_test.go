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

	"github.com/Askrike/ent/internal/agentproto"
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

func TestWorkerBuildsFlagWorkersOnAnotherCommit(t *testing.T) {
	now := time.Now()
	nodes := []api.Node{
		{ID: "a", Name: "current", Connected: true, Info: api.NodeInfo{Version: "v1-2-g4732f64", Commit: "4732f64d0e1f"}},
		{ID: "b", Name: "behind", Connected: true, Info: api.NodeInfo{Version: "desktop-20-gf124c38"}},
		{ID: "c", Name: "unknown", Info: api.NodeInfo{}},
	}
	updating := map[string]time.Time{"a": now, "b": now}
	got := workerBuilds(nodes, "v1-2-g4732f64", "4732f64d0e1f2a3b", updating, now)
	if got[0].Outdated || got[0].Updating {
		t.Errorf("a worker on the control plane's commit: %+v", got[0])
	}
	if !got[1].Outdated || got[1].Commit != "f124c38" || !got[1].Updating {
		t.Errorf("a worker on an older commit: %+v", got[1])
	}
	if got[2].Outdated {
		t.Errorf("a worker that never reported its build: %+v", got[2])
	}
	if _, still := updating["a"]; still {
		t.Error("a worker that caught up still shows as updating")
	}
	if got := workerBuilds(nodes[1:2], "v1-2-g4732f64", "4732f64", updating, now.Add(workerUpdatingFor+time.Second)); got[0].Updating {
		t.Error("a worker that never came back still shows as updating")
	}
}

func TestServersBuiltFromSourceCompareWithMain(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/Askrike/ent/commits/main":
			w.Write([]byte(`{"sha":"2222222bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`))
		case "/repos/Askrike/ent/compare/1111111aaaa...2222222bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb":
			w.Write([]byte(`{"status":"ahead","ahead_by":3}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gh.Close)
	oldAPI, oldVersion, oldCommit := githubAPI, version.Version, runningCommit
	githubAPI, version.Version = gh.URL, "v0.1.0-1-g1111111"
	runningCommit = func() string { return "1111111aaaa" }
	t.Cleanup(func() { githubAPI, version.Version, runningCommit = oldAPI, oldVersion, oldCommit })

	s := newTestServer(t)
	s.cfg.UpdatePublicKey = ""
	admin := addUser(t, s, "boss", true)
	got := decode[api.ServerUpdate](t, call(s, "GET", "/api/v1/admin/update?check=1", userToken(t, s, admin)))
	if got.Source != "main" || !got.Available || got.Behind != 3 || got.Latest != "2222222" || got.CurrentCommit != "1111111aaaa" || got.Command != "" || got.Repo != "https://github.com/Askrike/ent" {
		t.Fatalf("source build behind main: %+v", got)
	}

	runningCommit = func() string { return "2222222bbbb" }
	if got := decode[api.ServerUpdate](t, call(s, "GET", "/api/v1/admin/update?check=1", userToken(t, s, admin))); got.Available || got.Error != "" {
		t.Fatalf("source build on main: %+v", got)
	}
}

func TestAdminsCanAskAWorkerToUpdate(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "boss", true)
	if err := s.store.CreateNode(t.Context(), api.Node{ID: "node1", Name: "w1", Info: api.NodeInfo{Version: "v0-1-g0000000"}, CreatedAt: time.Now()}, "hash"); err != nil {
		t.Fatal(err)
	}
	c, _, worker := connectWorker(t, s, "node1")
	go func() {
		var m api.WorkerMessage
		if err := agentproto.ReadJSONLine(worker, &m); err != nil || m.Type != api.MsgUpdateWorker {
			return
		}
		s.handleWorkerMessage(c, resultFor(m.ID, api.WorkerUpdateResult{Started: true}))
	}()
	res := call(s, "POST", "/api/v1/admin/workers/node1/update", userToken(t, s, admin))
	if res.Code != http.StatusAccepted || !decode[api.WorkerUpdateResult](t, res).Started {
		t.Fatalf("update request: %d %s", res.Code, res.Body.String())
	}
	updateMu.Lock()
	_, marked := workersUpdating["node1"]
	delete(workersUpdating, "node1")
	updateMu.Unlock()
	if !marked {
		t.Fatal("the worker does not show as updating")
	}
	if got := call(s, "POST", "/api/v1/admin/workers/nope/update", userToken(t, s, admin)); got.Code != http.StatusNotFound {
		t.Fatalf("unknown worker: %d", got.Code)
	}
}

func resultFor(id uint64, payload any) api.WorkerMessage {
	b, _ := json.Marshal(payload)
	return api.WorkerMessage{ID: id, Type: api.MsgResult, Payload: b}
}
