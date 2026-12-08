package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

type fakeCopier struct {
	mu       sync.Mutex
	specs    []api.SandboxSpec
	deleted  []string
	failNext string
}

func (f *fakeCopier) creates() []api.SandboxSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]api.SandboxSpec(nil), f.specs...)
}

func (f *fakeCopier) deletes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.deleted...)
}

func (f *fakeCopier) fail(msg string) {
	f.mu.Lock()
	f.failNext = msg
	f.mu.Unlock()
}

func addWorker(t *testing.T, s *Server, nodeID string, memoryMB int, features ...string) *fakeCopier {
	t.Helper()
	ctx := t.Context()
	if err := s.store.CreateNode(ctx, api.Node{ID: nodeID, Name: "worker-" + nodeID, Info: api.NodeInfo{KVM: true, MemoryMB: memoryMB, Features: features}, CreatedAt: time.Now()}, "hash-"+nodeID); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpdateNodeRuntime(ctx, nodeID, nil, nil, &api.ImageStatus{State: api.ImageReady}, ""); err != nil {
		t.Fatal(err)
	}
	c, _, ctrl := connectWorker(t, s, nodeID)
	f := &fakeCopier{}
	go func() {
		for {
			var m api.WorkerMessage
			if err := agentproto.ReadJSONLine(ctrl, &m); err != nil {
				return
			}
			go f.answer(s, c, m)
		}
	}()
	return f
}

func (f *fakeCopier) answer(s *Server, c *workerConn, m api.WorkerMessage) {
	reply := api.WorkerMessage{ID: m.ID, Type: api.MsgResult}
	switch m.Type {
	case api.MsgCreateSandbox:
		var spec api.SandboxSpec
		json.Unmarshal(m.Payload, &spec)
		f.mu.Lock()
		f.specs = append(f.specs, spec)
		failure := f.failNext
		f.failNext = ""
		f.mu.Unlock()
		ws := api.WorkerSandbox{ID: spec.ID, State: api.SandboxStopped}
		if !spec.NoBoot {
			ws.State = api.SandboxStarting
		}
		if failure != "" {
			ws.State, ws.Error = api.SandboxError, failure
			reply.Error = failure
		}
		reply.Payload, _ = json.Marshal(ws)
	case api.MsgDeleteSandbox:
		var ref api.SandboxRef
		json.Unmarshal(m.Payload, &ref)
		f.mu.Lock()
		f.deleted = append(f.deleted, ref.ID)
		f.mu.Unlock()
	}
	s.handleWorkerMessage(c, reply)
}

func addSizedSandbox(t *testing.T, s *Server, userID, id, nodeID string, state api.SandboxState) store.SandboxRecord {
	t.Helper()
	rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: id, Name: "n" + id, NodeID: nodeID, State: state, Size: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 30, Repos: []string{"acme/web"}, CreatedAt: time.Now(), UserID: userID}}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func templateOf(t *testing.T, s *Server, token, ref string) api.Template {
	t.Helper()
	res := callBody(s, "GET", "/api/v1/templates/"+ref, token, "")
	if res.Code != http.StatusOK {
		t.Fatalf("get template %s: %d %s", ref, res.Code, res.Body.String())
	}
	return decode[api.Template](t, res)
}

func saveTemplate(t *testing.T, s *Server, token, body string) api.Template {
	t.Helper()
	res := callBody(s, "POST", "/api/v1/templates", token, body)
	if res.Code != http.StatusAccepted {
		t.Fatalf("save template: %d %s", res.Code, res.Body.String())
	}
	return decode[api.Template](t, res)
}

func waitTemplate(t *testing.T, s *Server, token, ref string, version int) api.Template {
	t.Helper()
	var tpl api.Template
	eventually(t, "template "+ref+" settles", func() bool {
		tpl = templateOf(t, s, token, ref)
		return tpl.State != api.TemplateSaving && tpl.Version >= version
	})
	return tpl
}

func gone(s *Server, id string) func() bool {
	return func() bool {
		_, err := s.store.Sandbox(context.Background(), id)
		return errors.Is(err, store.ErrNotFound)
	}
}

func TestSavingATemplateMakesAStoppedHiddenCopy(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	worker := addWorker(t, s, "node", 32768, api.FeatureFork, api.FeatureTemplate)
	addSizedSandbox(t, s, alice.ID, "sbsrc", "node", api.SandboxRunning)

	saving := saveTemplate(t, s, token, `{"name":"Web-Stack","sandbox":"nsbsrc","setup":"cd ~/web && git pull"}`)
	if saving.Name != "web-stack" || saving.State != api.TemplateSaving || saving.Version != 0 {
		t.Fatalf("saving %+v", saving)
	}
	v1 := waitTemplate(t, s, token, "web-stack", 1)
	if v1.State != api.TemplateReady || v1.Version != 1 || v1.SourceName != "nsbsrc" || v1.Setup != "cd ~/web && git pull" || v1.DiskGB != 30 || v1.NodeName != "worker-node" {
		t.Fatalf("version 1 %+v", v1)
	}
	specs := worker.creates()
	if len(specs) != 1 || !specs[0].NoBoot || specs[0].From != "sbsrc" {
		t.Fatalf("worker was asked for %+v", specs)
	}
	backing := specs[0].ID
	rec, _ := s.store.Sandbox(t.Context(), backing)
	if !rec.TemplateCopy() || rec.State != api.SandboxStopped {
		t.Fatalf("backing copy %+v", rec)
	}

	list := decode[[]api.Sandbox](t, callBody(s, "GET", "/api/v1/sandboxes", token, ""))
	if len(list) != 1 || list[0].ID != "sbsrc" {
		t.Fatalf("the sandbox list shows %+v", list)
	}
	admin := addUser(t, s, "root", true)
	if list := decode[[]api.Sandbox](t, callBody(s, "GET", "/api/v1/sandboxes", userToken(t, s, admin), "")); len(list) != 1 {
		t.Fatalf("the admin's sandbox list shows %d sandboxes", len(list))
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/sandboxes/" + backing},
		{"GET", "/api/v1/sandboxes/" + rec.Name},
		{"POST", "/api/v1/sandboxes/" + backing + "/start"},
		{"POST", "/api/v1/sandboxes/" + backing + "/exec"},
		{"POST", "/api/v1/sandboxes/" + backing + "/fork"},
		{"POST", "/api/v1/sandboxes/" + backing + "/ports"},
		{"DELETE", "/api/v1/sandboxes/" + backing},
	} {
		if got := call(s, c.method, c.path, userToken(t, s, admin)); got.Code != http.StatusNotFound {
			t.Errorf("%s %s on a template copy: %d", c.method, c.path, got.Code)
		}
	}
	if got := callBody(s, "POST", "/api/v1/triggers", token, `{"name":"qa","sandbox":"`+backing+`","prompt":"x"}`); got.Code != http.StatusNotFound {
		t.Fatalf("a trigger could target the copy: %d", got.Code)
	}
	if got := callBody(s, "POST", "/api/v1/templates", token, `{"name":"again","sandbox":"`+backing+`"}`); got.Code != http.StatusNotFound {
		t.Fatalf("a template copy was saved as a template: %d", got.Code)
	}
	me := decode[api.User](t, callBody(s, "GET", "/api/v1/me", token, ""))
	if me.Usage.Sandboxes != 1 || me.Usage.DiskGB != 60 || me.Usage.MemoryMB != 4096 {
		t.Fatalf("usage %+v", me.Usage)
	}

	saveTemplate(t, s, token, `{"name":"web-stack","sandbox":"sbsrc"}`)
	v2 := waitTemplate(t, s, token, "web-stack", 2)
	if v2.Version != 2 || v2.Setup != "cd ~/web && git pull" {
		t.Fatalf("version 2 kept no setup: %+v", v2)
	}
	eventually(t, "the version 1 copy is deleted", gone(s, backing))
	if d := worker.deletes(); len(d) != 1 || d[0] != backing {
		t.Fatalf("worker deleted %v", d)
	}
	saveTemplate(t, s, token, `{"name":"web-stack","sandbox":"sbsrc","setup":""}`)
	if v3 := waitTemplate(t, s, token, "web-stack", 3); v3.Setup != "" {
		t.Fatalf("an empty setup did not clear it: %+v", v3)
	}
	if list := decode[[]api.Template](t, callBody(s, "GET", "/api/v1/templates", token, "")); len(list) != 1 {
		t.Fatalf("templates %+v", list)
	}
	bob := addUser(t, s, "bob", false)
	if got := callBody(s, "GET", "/api/v1/templates/"+v1.ID, userToken(t, s, bob), ""); got.Code != http.StatusNotFound {
		t.Fatalf("bob read alice's template: %d", got.Code)
	}
	if got := callBody(s, "POST", "/api/v1/templates", userToken(t, s, bob), `{"name":"steal","sandbox":"sbsrc"}`); got.Code != http.StatusNotFound {
		t.Fatalf("bob saved alice's sandbox: %d", got.Code)
	}
}

func TestAFailedSaveKeepsTheOldVersion(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	worker := addWorker(t, s, "node", 32768, api.FeatureFork, api.FeatureTemplate)
	addSizedSandbox(t, s, alice.ID, "sbsrc", "node", api.SandboxStopped)

	worker.fail("no space left on device")
	saveTemplate(t, s, token, `{"name":"base","sandbox":"sbsrc"}`)
	first := waitTemplate(t, s, token, "base", 0)
	if first.State != api.TemplateFailed || first.Version != 0 || !strings.Contains(first.Error, "no space") {
		t.Fatalf("failed first save %+v", first)
	}
	if got := callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"base"}`); got.Code != http.StatusConflict {
		t.Fatalf("created from a template without a version: %d %s", got.Code, got.Body.String())
	}

	saveTemplate(t, s, token, `{"name":"base","sandbox":"sbsrc","setup":"make"}`)
	v1 := waitTemplate(t, s, token, "base", 1)
	if v1.State != api.TemplateReady || v1.Error != "" {
		t.Fatalf("version 1 %+v", v1)
	}
	tpl, _ := s.store.Template(t.Context(), v1.ID)
	keep := tpl.SandboxID

	worker.fail("cp: read error")
	saveTemplate(t, s, token, `{"name":"base","sandbox":"sbsrc","setup":"broken"}`)
	after := waitTemplate(t, s, token, "base", 1)
	failedCopy := worker.creates()[2].ID
	if after.State != api.TemplateReady || after.Version != 1 || after.Setup != "make" || !strings.Contains(after.Error, "read error") {
		t.Fatalf("after a failed re-save %+v", after)
	}
	tpl, _ = s.store.Template(t.Context(), v1.ID)
	if tpl.SandboxID != keep {
		t.Fatalf("the template moved to %s", tpl.SandboxID)
	}
	eventually(t, "the failed copy is deleted", gone(s, failedCopy))
	if _, err := s.store.Sandbox(t.Context(), keep); err != nil {
		t.Fatalf("the old version's copy is gone: %v", err)
	}
	res := callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"base"}`)
	if res.Code != http.StatusCreated {
		t.Fatalf("create from the kept version: %d %s", res.Code, res.Body.String())
	}
	if sb := decode[api.Sandbox](t, res); sb.TemplateVersion != 1 || sb.Setup == nil || sb.Setup.Command != "make" {
		t.Fatalf("sandbox %+v", sb)
	}
}

func TestCreatingFromATemplate(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	worker := addWorker(t, s, "node", 32768, api.FeatureFork, api.FeatureTemplate)
	addSizedSandbox(t, s, alice.ID, "sbsrc", "node", api.SandboxStopped)
	saveTemplate(t, s, token, `{"name":"web","sandbox":"sbsrc","setup":"npm ci"}`)
	tpl := waitTemplate(t, s, token, "web", 1)
	backing := worker.creates()[0].ID

	if got := callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"nope"}`); got.Code != http.StatusNotFound {
		t.Fatalf("unknown template: %d", got.Code)
	}
	if got := callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"web","repos":["acme/other"]}`); got.Code != http.StatusBadRequest {
		t.Fatalf("repos with a template: %d", got.Code)
	}
	res := callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"web","name":"pr-1"}`)
	if res.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", res.Code, res.Body.String())
	}
	sb := decode[api.Sandbox](t, res)
	if sb.Name != "pr-1" || sb.Template != "web" || sb.TemplateID != tpl.ID || sb.TemplateVersion != 1 || sb.CPUs != 2 || sb.MemoryMB != 4096 || sb.DiskGB != 30 || sb.Size != "small" {
		t.Fatalf("sandbox %+v", sb)
	}
	if sb.Setup == nil || sb.Setup.State != api.SetupPending || sb.Setup.Command != "npm ci" || len(sb.Repos) != 1 {
		t.Fatalf("setup %+v repos %v", sb.Setup, sb.Repos)
	}
	eventually(t, "the worker is asked to copy", func() bool { return len(worker.creates()) == 2 })
	spec := worker.creates()[1]
	if spec.From != backing || spec.NoBoot || spec.ID != sb.ID {
		t.Fatalf("spec %+v", spec)
	}
	res = callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"`+tpl.ID+`","size":"large"}`)
	if res.Code != http.StatusCreated {
		t.Fatalf("create by id: %d %s", res.Code, res.Body.String())
	}
	if big := decode[api.Sandbox](t, res); big.CPUs != 8 || big.DiskGB != 100 {
		t.Fatalf("resized sandbox %+v", big)
	}
	bob := addUser(t, s, "bob", false)
	if got := callBody(s, "POST", "/api/v1/sandboxes", userToken(t, s, bob), `{"from":"`+tpl.ID+`"}`); got.Code != http.StatusNotFound {
		t.Fatalf("bob created from alice's template: %d", got.Code)
	}
}

func TestTemplateCopiesNeedNoMemory(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	alice := addUser(t, s, "alice", false)
	if err := s.store.SetUserQuota(ctx, alice.ID, api.Quota{CPUs: 2, MemoryMB: 4096, DiskGB: 200}); err != nil {
		t.Fatal(err)
	}
	token := userToken(t, s, alice)
	addWorker(t, s, "node", 6144, api.FeatureFork, api.FeatureTemplate)
	addSizedSandbox(t, s, alice.ID, "sbsrc", "node", api.SandboxRunning)

	if got := call(s, "POST", "/api/v1/sandboxes/sbsrc/fork", token); got.Code == http.StatusCreated {
		t.Fatal("a fork that needs memory fit, so this test proves nothing")
	}
	saveTemplate(t, s, token, `{"name":"base","sandbox":"sbsrc"}`)
	if tpl := waitTemplate(t, s, token, "base", 1); tpl.State != api.TemplateReady {
		t.Fatalf("template %+v", tpl)
	}
	nodes := decode[[]api.Node](t, callBody(s, "GET", "/api/v1/nodes", token, ""))
	if len(nodes) != 1 || nodes[0].AllocMemMB != 4096 || nodes[0].Sandboxes != 1 {
		t.Fatalf("node %+v", nodes)
	}
	recs, _ := s.store.ListUserSandboxes(ctx, alice.ID)
	if used := usageOf(recs); used.MemoryMB != 4096 || used.CPUs != 2 || used.DiskGB != 60 {
		t.Fatalf("usage %+v", used)
	}
	if err := s.store.SetUserQuota(ctx, alice.ID, api.Quota{DiskGB: 60}); err != nil {
		t.Fatal(err)
	}
	if got := callBody(s, "POST", "/api/v1/templates", token, `{"name":"base","sandbox":"sbsrc"}`); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "disk") {
		t.Fatalf("a save over the disk quota: %d %s", got.Code, got.Body.String())
	}
	if tpl := templateOf(t, s, token, "base"); tpl.Version != 1 || tpl.State != api.TemplateReady {
		t.Fatalf("a refused save changed the template: %+v", tpl)
	}
}

func TestOlderWorkersCannotSaveTemplates(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addWorker(t, s, "node", 32768, api.FeatureFork)
	addSizedSandbox(t, s, alice.ID, "sbsrc", "node", api.SandboxStopped)
	res := callBody(s, "POST", "/api/v1/templates", token, `{"name":"base","sandbox":"sbsrc"}`)
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "restart its bat-worker") {
		t.Fatalf("got %d %s", res.Code, res.Body.String())
	}
	if list := decode[[]api.Template](t, callBody(s, "GET", "/api/v1/templates", token, "")); len(list) != 0 {
		t.Fatalf("a refused first save left %+v", list)
	}
}

func TestDeletingATemplate(t *testing.T) {
	s, _ := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	worker := addWorker(t, s, "node", 32768, api.FeatureFork, api.FeatureTemplate)
	addSizedSandbox(t, s, alice.ID, "sbsrc", "node", api.SandboxStopped)
	saveTemplate(t, s, token, `{"name":"base","sandbox":"sbsrc"}`)
	waitTemplate(t, s, token, "base", 1)
	backing := worker.creates()[0].ID

	createTrigger(t, s, token, `{"name":"nightly","target":"template","template":"base","prompt":"go"}`)
	res := callBody(s, "DELETE", "/api/v1/templates/base", token, "")
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "nightly") {
		t.Fatalf("delete while a trigger uses it: %d %s", res.Code, res.Body.String())
	}
	callBody(s, "DELETE", "/api/v1/triggers/nightly", token, "")
	if got := callBody(s, "DELETE", "/api/v1/templates/base", token, ""); got.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", got.Code, got.Body.String())
	}
	eventually(t, "the backing copy is deleted", gone(s, backing))
	if got := callBody(s, "GET", "/api/v1/templates/base", token, ""); got.Code != http.StatusNotFound {
		t.Fatalf("deleted template still answers: %d", got.Code)
	}
	if _, err := s.store.Sandbox(t.Context(), "sbsrc"); err != nil {
		t.Fatalf("the source sandbox went with the template: %v", err)
	}
}

func installTemplateDeps(f *fakeTriggerWorld, setup *api.SandboxSetup) {
	f.s.triggers.deps.fromTemplate = func(ctx context.Context, tpl store.TemplateRecord, name string, owner api.User) (store.SandboxRecord, error) {
		rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb" + randomID(10), Name: name, NodeID: "node", State: api.SandboxCreating, Size: "small", UserID: owner.ID, CreatedAt: time.Now().UTC(), TemplateID: tpl.ID, TemplateVersion: tpl.Version, Setup: setup}}
		return rec, f.s.store.CreateSandbox(ctx, rec)
	}
	f.s.triggers.deps.waitSetup = func(ctx context.Context, id string) (store.SandboxRecord, error) {
		if setup != nil {
			f.s.store.FinishSandboxSetup(ctx, id, setup.State, setup.Log)
		}
		return f.s.store.Sandbox(ctx, id)
	}
}

func readyTemplate(t *testing.T, s *Server, userID, name string, versions int) store.TemplateRecord {
	t.Helper()
	ctx := t.Context()
	id := "tp" + randomID(10)
	if err := s.store.CreateTemplate(ctx, store.TemplateRecord{Template: api.Template{ID: id, UserID: userID, Name: name, CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	for v := 1; v <= versions; v++ {
		copyID := "sb" + randomID(10)
		if err := s.store.CreateSandbox(ctx, store.SandboxRecord{Sandbox: api.Sandbox{ID: copyID, Name: templateCopyName(id, v), NodeID: "node", State: api.SandboxStopped, UserID: userID, CreatedAt: time.Now()}, BackingFor: id}); err != nil {
			t.Fatal(err)
		}
		if err := s.store.BeginTemplateSave(ctx, id, copyID, "", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.CommitTemplateSave(ctx, id, copyID); err != nil {
			t.Fatal(err)
		}
	}
	tpl, err := s.store.Template(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return tpl
}

func TestTemplateTriggerRunsFromTheCurrentVersion(t *testing.T) {
	s, f := newTriggerWorld(t)
	installTemplateDeps(f, &api.SandboxSetup{Command: "npm ci", State: api.SetupDone, Log: "added 12 packages"})
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	readyTemplate(t, s, alice.ID, "web", 3)

	if got := callBody(s, "POST", "/api/v1/triggers", token, `{"name":"qa","target":"template","prompt":"x"}`); got.Code != http.StatusBadRequest {
		t.Fatalf("template target without a template: %d", got.Code)
	}
	if got := callBody(s, "POST", "/api/v1/triggers", token, `{"name":"qa","target":"template","template":"missing","prompt":"x"}`); got.Code != http.StatusNotFound {
		t.Fatalf("unknown template: %d", got.Code)
	}
	tr := createTrigger(t, s, token, `{"name":"qa","template":"web","prompt":"test {{sha}}","cleanup":"delete"}`)
	if tr.Target != api.TriggerTargetTemplate || tr.TemplateName != "web" || tr.SandboxID != "" {
		t.Fatalf("trigger %+v", tr)
	}
	fired := decode[api.TriggerRun](t, callBody(s, "POST", "/api/v1/triggers/qa/run", token, `{"sha":"abc"}`))
	s.triggers.wg.Wait()
	run := runOf(t, s, fired.ID)
	if run.Status != api.TriggerRunRunning || run.TemplateVersion != 3 || !strings.HasPrefix(run.SandboxName, "qa-") || run.SessionID == "" {
		t.Fatalf("run %+v", run.TriggerRun)
	}
	runs := decode[[]api.TriggerRun](t, callBody(s, "GET", "/api/v1/triggers/qa/runs", token, ""))
	if len(runs) != 1 || runs[0].TemplateVersion != 3 {
		t.Fatalf("run list %+v", runs)
	}
	f.setSession(run.SessionID, "busy")
	s.checkTriggerRuns(t.Context())
	f.setSession(run.SessionID, "idle")
	s.checkTriggerRuns(t.Context())
	if got := runOf(t, s, run.ID); got.Status != api.TriggerRunFinished {
		t.Fatalf("run ended as %s", got.Status)
	}
	if len(f.removed) != 1 || f.removed[0] != run.SandboxID {
		t.Fatalf("cleanup removed %v", f.removed)
	}
}

func TestAFailedSetupFailsTheRun(t *testing.T) {
	s, f := newTriggerWorld(t)
	installTemplateDeps(f, &api.SandboxSetup{Command: "npm ci", State: api.SetupFailed, Log: "npm ERR! missing script\nsetup exited with 1"})
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	readyTemplate(t, s, alice.ID, "web", 1)
	createTrigger(t, s, token, `{"name":"qa","target":"template","template":"web","prompt":"go","cleanup":"keep"}`)
	fired := decode[api.TriggerRun](t, callBody(s, "POST", "/api/v1/triggers/qa/run", token, `{}`))
	s.triggers.wg.Wait()
	run := runOf(t, s, fired.ID)
	if run.Status != api.TriggerRunFailed || run.Outcome != api.TriggerOutcomeFail || !strings.Contains(run.Summary, "missing script") || !strings.Contains(run.Error, "setup") || run.SessionID != "" {
		t.Fatalf("run %+v", run.TriggerRun)
	}
	if len(f.prompts) != 0 {
		t.Fatal("Claude started after the setup failed")
	}
	if len(f.removed)+len(f.stopped) != 0 {
		t.Fatalf("keep cleanup touched the sandbox: %v %v", f.removed, f.stopped)
	}
}

func TestSetupLogKeepsTheTail(t *testing.T) {
	b := &tailBuffer{limit: 8}
	b.Write([]byte("0123456789"))
	b.Write([]byte("ab"))
	if got := b.String(); got != "456789ab" {
		t.Fatalf("tail %q", got)
	}
}
