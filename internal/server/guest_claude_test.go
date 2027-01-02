package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type recordingAgent struct {
	mu      sync.Mutex
	scripts []string
}

func (a *recordingAgent) serve(stream net.Conn) {
	defer stream.Close()
	r := bufio.NewReader(stream)
	var hdr api.StreamHeader
	var req agentproto.Request
	if agentproto.ReadJSONLine(r, &hdr) != nil || agentproto.ReadJSONLine(r, &req) != nil || req.Op != agentproto.OpExec {
		return
	}
	a.mu.Lock()
	a.scripts = append(a.scripts, req.Exec.Shell)
	a.mu.Unlock()
	agentproto.WriteJSONLine(stream, agentproto.Response{OK: true})
	agentproto.NewFrameWriter(stream).WriteJSON(agentproto.FrameExit, agentproto.ExitStatus{Code: 0})
}

func (a *recordingAgent) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.scripts
	a.scripts = nil
	return out
}

type guestFixture struct {
	s          *Server
	agent      *recordingAgent
	sandbox    store.SandboxRecord
	carolToken string
	bob        api.User
	bobToken   string
}

func newGuestFixture(t *testing.T) guestFixture {
	t.Helper()
	s := newTestServer(t)
	if err := s.store.CreateNode(t.Context(), api.Node{ID: "node1", Name: "node1", Info: api.NodeInfo{Arch: "amd64"}, CreatedAt: time.Now()}, "hash"); err != nil {
		t.Fatal(err)
	}
	agent := &recordingAgent{}
	_, worker, _ := connectWorker(t, s, "node1")
	go func() {
		for {
			stream, err := worker.Accept()
			if err != nil {
				return
			}
			go agent.serve(stream)
		}
	}()
	carol := addUser(t, s, "carol", false)
	bob := addUser(t, s, "bob", false)
	if _, err := s.addClaudeAccount(t.Context(), carol.ID, claudeSecret{Token: "carol-claude-token", Kind: "token"}, true); err != nil {
		t.Fatal(err)
	}
	sb := runningSandbox(t, s, carol, "node1")
	f := guestFixture{s: s, agent: agent, sandbox: sb, carolToken: userToken(t, s, carol), bob: bob, bobToken: userToken(t, s, bob)}
	if rec := sendJSON(s, "PUT", "/api/v1/sandboxes/"+sb.ID+"/members", f.carolToken, api.ShareSandboxRequest{Login: "bob", Role: api.RoleUse}); rec.Code != http.StatusOK {
		t.Fatalf("share: %d %s", rec.Code, rec.Body)
	}
	return f
}

func (f guestFixture) start(t *testing.T, token string, body api.NewSession) (api.ClaudeSession, string, int) {
	t.Helper()
	f.agent.take()
	rec := sendJSON(f.s, "POST", "/api/v1/sandboxes/"+f.sandbox.ID+"/sessions", token, body)
	var session api.ClaudeSession
	json.Unmarshal(rec.Body.Bytes(), &session)
	var start string
	for _, script := range f.agent.take() {
		if strings.Contains(script, "tmux new-session") {
			start = script
		}
	}
	return session, start, rec.Code
}

func carries(script, token string) bool {
	return strings.Contains(script, base64.StdEncoding.EncodeToString([]byte(token)))
}

func TestAGuestRunsSessionsOnTheOwnersClaudeUnlessTheyPickTheirOwn(t *testing.T) {
	f := newGuestFixture(t)
	if _, err := f.s.addClaudeAccount(t.Context(), f.bob.ID, claudeSecret{Token: "bob-claude-token", Kind: "token"}, true); err != nil {
		t.Fatal(err)
	}
	byDefault, script, code := f.start(t, f.bobToken, api.NewSession{Prompt: "hi"})
	if code != http.StatusCreated || carries(script, "bob-claude-token") || byDefault.Guest == nil || byDefault.Guest.Label != "carol's Claude" {
		t.Fatalf("guest session by default: %d %+v, carries bob's token %v", code, byDefault.Guest, carries(script, "bob-claude-token"))
	}
	session, script, code := f.start(t, f.bobToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeMine})
	if code != http.StatusCreated || !carries(script, "bob-claude-token") || carries(script, "carol-claude-token") {
		t.Fatalf("guest session: %d, carries bob's token %v", code, carries(script, "bob-claude-token"))
	}
	if session.Guest == nil || session.Guest.Label != "Your Claude" {
		t.Fatalf("bob's own session is labelled %+v, want Your Claude", session.Guest)
	}
	rec, err := f.s.store.SessionByClaude(t.Context(), f.sandbox.ID, session.ID)
	if err != nil || rec.ClaudeUserID != f.bob.ID {
		t.Fatalf("session record: %+v %v", rec, err)
	}
	if got := f.s.resumeClaudeToken(t.Context(), f.sandbox.ID, session.ID); got != "bob-claude-token" {
		t.Fatalf("resume would run on %q", got)
	}

	owners, script, code := f.start(t, f.bobToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeOwner})
	if code != http.StatusCreated || carries(script, "bob-claude-token") || owners.Guest == nil || owners.Guest.Label != "carol's Claude" {
		t.Fatalf("guest session on the owner's account: %d %+v", code, owners.Guest)
	}

	carols, script, code := f.start(t, f.carolToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeMine})
	if code != http.StatusCreated || carries(script, "bob-claude-token") || carols.Guest != nil {
		t.Fatalf("owner's session: %d %+v", code, carols.Guest)
	}

	if _, _, code := f.start(t, f.bobToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeMine, Engine: engineACP}); code != http.StatusBadRequest {
		t.Fatalf("guest account with the ACP engine: %d", code)
	}
	if _, _, code := f.start(t, f.bobToken, api.NewSession{Prompt: "hi", Claude: "someone"}); code != http.StatusBadRequest {
		t.Fatalf("unknown claude choice: %d", code)
	}
}

func TestAGuestWithoutAClaudeAccountFallsBackToTheOwnersOnlyWhenTheyDidNotAskForTheirOwn(t *testing.T) {
	f := newGuestFixture(t)
	session, script, code := f.start(t, f.bobToken, api.NewSession{Prompt: "hi"})
	if code != http.StatusCreated || session.Guest == nil || session.Guest.Label != "carol's Claude" || !strings.Contains(script, `rm -f "$state/`+session.ID+`.claude"`) {
		t.Fatalf("default without an account: %d %+v", code, session.Guest)
	}
	rec := sendJSON(f.s, "POST", "/api/v1/sandboxes/"+f.sandbox.ID+"/sessions", f.bobToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeMine})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Settings → Claude Code") {
		t.Fatalf("asking for their own account without one: %d %s", rec.Code, rec.Body)
	}
}

func TestRemovingAGuestStopsTheSessionsOnTheirClaudeAccount(t *testing.T) {
	for _, remove := range []string{"unshare", "view", "leave"} {
		t.Run(remove, func(t *testing.T) {
			f := newGuestFixture(t)
			if _, err := f.s.addClaudeAccount(t.Context(), f.bob.ID, claudeSecret{Token: "bob-claude-token", Kind: "token"}, true); err != nil {
				t.Fatal(err)
			}
			session, _, code := f.start(t, f.bobToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeMine})
			if code != http.StatusCreated {
				t.Fatalf("start: %d", code)
			}
			f.agent.take()
			var res int
			switch remove {
			case "unshare":
				res = call(f.s, "DELETE", "/api/v1/sandboxes/"+f.sandbox.ID+"/members/bob", f.carolToken).Code
			case "view":
				res = sendJSON(f.s, "PUT", "/api/v1/sandboxes/"+f.sandbox.ID+"/members", f.carolToken, api.ShareSandboxRequest{Login: "bob", Role: api.RoleView}).Code
			case "leave":
				res = call(f.s, "DELETE", "/api/v1/sandboxes/"+f.sandbox.ID+"/membership", f.bobToken).Code
			}
			if res >= 300 {
				t.Fatalf("%s: %d", remove, res)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				rec, _ := f.s.store.SessionByClaude(t.Context(), f.sandbox.ID, session.ID)
				stopped := false
				for _, script := range f.agent.take() {
					stopped = stopped || strings.Contains(script, session.ID) && strings.Contains(script, "kill -TERM")
				}
				if stopped && rec.ClaudeUserID == "" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the guest's session kept running on their account after %s: %+v", remove, rec)
				}
				time.Sleep(20 * time.Millisecond)
			}
			if got := f.s.resumeClaudeToken(t.Context(), f.sandbox.ID, session.ID); got != "" {
				t.Fatalf("resuming after %s would still use the guest's account", remove)
			}
		})
	}
}

func TestTheClaudeAccountScriptsHandTheTokenOnlyToTheSession(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	state := t.TempDir()
	sid := "abcdef12-0000-4000-8000-000000000000"
	script := "state=" + state + "\nexport ANTHROPIC_API_KEY=owner-key\n" + stageClaudeAccount(sid, "guest 'token' $(touch "+filepath.Join(state, "injected")+")") + "\nls -l \"$state/" + sid + ".claude\" | cut -c1-10\n" + loadClaudeAccount(sid) + "\nprintf '%s|%s' \"$CLAUDE_CODE_OAUTH_TOKEN\" \"${ANTHROPIC_API_KEY-unset}\""
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if want := "-rw-------\nguest 'token' $(touch " + filepath.Join(state, "injected") + ")|unset"; string(out) != want {
		t.Fatalf("got %q want %q", out, want)
	}
	if _, err := os.Stat(filepath.Join(state, "injected")); !os.IsNotExist(err) {
		t.Fatal("the token was run as a command")
	}
	if _, err := os.Stat(filepath.Join(state, sid+".claude")); !os.IsNotExist(err) {
		t.Fatal("the token file stayed on disk after Claude read it")
	}
	out, err = exec.Command("bash", "-c", "state="+state+"\nexport ANTHROPIC_API_KEY=owner-key\n"+stageClaudeAccount(sid, "")+"\n"+loadClaudeAccount(sid)+"\nprintf '%s|%s' \"${CLAUDE_CODE_OAUTH_TOKEN-unset}\" \"$ANTHROPIC_API_KEY\"").CombinedOutput()
	if err != nil || string(out) != "unset|owner-key" {
		t.Fatalf("without a guest token: %q %v", out, err)
	}
}

func TestTheOwnerSeesWhichGuestStartedASessionAndOnWhoseClaude(t *testing.T) {
	f := newGuestFixture(t)
	if _, err := f.s.addClaudeAccount(t.Context(), f.bob.ID, claudeSecret{Token: "bob-claude-token", Kind: "token"}, true); err != nil {
		t.Fatal(err)
	}
	onBob, _, _ := f.start(t, f.bobToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeMine})
	onCarol, _, _ := f.start(t, f.bobToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeOwner})
	carolsOwn, _, _ := f.start(t, f.carolToken, api.NewSession{Prompt: "hi"})
	carol, err := f.s.store.User(t.Context(), f.sandbox.UserID)
	if err != nil {
		t.Fatal(err)
	}
	asCarol := context.WithValue(t.Context(), principalKey{}, principal{user: carol})
	label := func(id string) string {
		rec, err := f.s.store.SessionByClaude(t.Context(), f.sandbox.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		run, ok := f.s.guestRun(asCarol, rec, map[string]string{})
		if !ok {
			return ""
		}
		return run.Label + " | " + run.Title
	}
	if got := label(onBob.ID); got != "bob's Claude | Started by bob · Runs on bob's Claude account" {
		t.Fatalf("carol sees bob's own-account session as %q", got)
	}
	if got := label(onCarol.ID); got != "bob · your Claude | Started by bob · Runs on your Claude account" {
		t.Fatalf("carol sees bob's session on her account as %q", got)
	}
	if got := label(carolsOwn.ID); got != "" {
		t.Fatalf("carol's own session is labelled %q", got)
	}
}

func TestAGuestSeesOnlyTheirOwnSessionsOfASharedSandboxAmongTheirSessions(t *testing.T) {
	f := newGuestFixture(t)
	onCarol, _, _ := f.start(t, f.bobToken, api.NewSession{Prompt: "hi"})
	carolsOwn, _, _ := f.start(t, f.carolToken, api.NewSession{Prompt: "hi"})
	f.s.sessionCache.mu.Lock()
	f.s.sessionCache.list = func(context.Context, api.Sandbox) ([]api.ClaudeSession, error) {
		return []api.ClaudeSession{{ID: onCarol.ID, SandboxID: f.sandbox.ID}, {ID: carolsOwn.ID, SandboxID: f.sandbox.ID}}, nil
	}
	f.s.sessionCache.entries = map[string]*listingCacheEntry[api.ClaudeSession]{}
	f.s.sessionCache.mu.Unlock()
	rec := call(f.s, "GET", "/api/v1/sessions?scope=mine", f.bobToken)
	var listed []api.ClaudeSession
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(listed) != 1 || listed[0].ID != onCarol.ID || listed[0].Guest == nil || listed[0].Guest.Label != "carol's Claude" {
		t.Fatalf("bob's sessions: %+v", listed)
	}
}

func TestAGuestAccountSessionCannotSwitchToTheACPEngine(t *testing.T) {
	f := newGuestFixture(t)
	if _, err := f.s.addClaudeAccount(t.Context(), f.bob.ID, claudeSecret{Token: "bob-claude-token", Kind: "token"}, true); err != nil {
		t.Fatal(err)
	}
	session, _, _ := f.start(t, f.bobToken, api.NewSession{Prompt: "hi", Claude: api.ClaudeMine})
	for _, token := range []string{f.bobToken, f.carolToken} {
		rec := sendJSON(f.s, "POST", "/api/v1/sandboxes/"+f.sandbox.ID+"/sessions/"+session.ID+"/engine", token, api.SessionEngine{Engine: engineACP})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "terminal engine") {
			t.Fatalf("switching a guest-account session to ACP: %d %s", rec.Code, rec.Body)
		}
	}
}
