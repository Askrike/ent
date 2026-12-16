package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func configuredFile(cfg *agentproto.Configure, path string) (agentproto.File, bool) {
	for _, f := range cfg.Files {
		if f.Path == path {
			return f, true
		}
	}
	return agentproto.File{}, false
}

func configuredMCPServers(t *testing.T, cfg *agentproto.Configure) map[string]any {
	t.Helper()
	f, ok := configuredFile(cfg, "/home/user/.claude.json")
	if !ok {
		t.Fatal("no .claude.json in the configuration")
	}
	var claudeJSON struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(f.Content, &claudeJSON); err != nil {
		t.Fatal(err)
	}
	return claudeJSON.MCPServers
}

func ownerWithEverything(t *testing.T, s *Server) api.User {
	t.Helper()
	ctx := t.Context()
	owner := addUser(t, s, "owner", false)
	if err := s.store.SetEnvVar(ctx, owner.ID, "OWNER_SECRET", "sk-owner", true); err != nil {
		t.Fatal(err)
	}
	putClaudeToken(t, s, owner, `{"token":"sk-ant-oat01-owner-claude-token"}`)
	if err := s.setUserSetting(ctx, owner.ID, sandboxAccessKey, sandboxAccessSetting{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.setUserSetting(ctx, owner.ID, "git", api.GitIdentity{Name: "Owner Person", Email: "owner@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := s.setUserSetting(ctx, owner.ID, githubPATSetting, githubPAT{Token: "ghp-owner", Account: "owner", ID: 42}); err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestNormalSandboxGetsTheOwnersCredentials(t *testing.T) {
	s := newTestServer(t)
	owner := ownerWithEverything(t, s)
	rec := addSandbox(t, s, owner.ID, "sbnormal", "")
	cfg, err := s.buildConfigure(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env["OWNER_SECRET"] != "sk-owner" || cfg.Env["ENT_SANDBOX_TOKEN"] == "" {
		t.Fatalf("a normal sandbox lost the owner's environment or sandbox token: %v", cfg.Env)
	}
	if f, ok := configuredFile(cfg, sandboxClaudeCredentials); !ok || f.Remove {
		t.Fatal("a normal sandbox did not get the owner's Claude sign-in")
	}
	servers := configuredMCPServers(t, cfg)
	if servers[appsMCPServer] == nil || servers[entMCPServer] == nil {
		t.Fatalf("a normal sandbox lost the apps or ent MCP server: %v", servers)
	}
}

func TestCleanSandboxGetsNoneOfTheOwnersCredentials(t *testing.T) {
	s := newTestServer(t)
	owner := ownerWithEverything(t, s)
	rec := store.SandboxRecord{
		Sandbox: api.Sandbox{ID: "sbclean", Name: "clean-agent", NodeID: "node", State: api.SandboxStopped, Size: "small", CreatedAt: time.Now(), UserID: owner.ID, Clean: true},
		Env:     map[string]string{"AGENT_KEY": "given-at-creation"},
	}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	stored, err := s.store.Sandbox(t.Context(), "sbclean")
	if err != nil || !stored.Clean {
		t.Fatalf("the clean flag was not stored: %+v %v", stored.Sandbox, err)
	}
	cfg, err := s.buildConfigure(t.Context(), stored)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env["AGENT_KEY"] != "given-at-creation" {
		t.Fatalf("the sandbox's own environment is missing: %v", cfg.Env)
	}
	if _, leaked := cfg.Env["OWNER_SECRET"]; leaked {
		t.Fatal("a clean sandbox got the owner's environment")
	}
	if _, leaked := cfg.Env["ENT_SANDBOX_TOKEN"]; leaked {
		t.Fatal("a clean sandbox got a sandbox token")
	}
	for _, path := range []string{sandboxClaudeCredentials, sandboxClaudeToken} {
		if f, ok := configuredFile(cfg, path); !ok || !f.Remove {
			t.Fatalf("a clean sandbox was not told to remove %s", path)
		}
	}
	servers := configuredMCPServers(t, cfg)
	if servers[appsMCPServer] != nil || servers[entMCPServer] != nil {
		t.Fatalf("a clean sandbox got the apps or ent MCP server: %v", servers)
	}
	gitconfig, _ := configuredFile(cfg, "/etc/gitconfig")
	for _, leak := range []string{"git-credential", "Owner Person", "owner@example.com", "owner"} {
		if strings.Contains(string(gitconfig.Content), leak) {
			t.Fatalf("a clean sandbox's gitconfig holds %q:\n%s", leak, gitconfig.Content)
		}
	}
	memory, _ := configuredFile(cfg, "/etc/claude-code/CLAUDE.md")
	if !strings.Contains(string(memory.Content), "## Clean sandbox") {
		t.Fatal("Claude in a clean sandbox is not told that it is clean")
	}
	for _, f := range cfg.Files {
		for _, leak := range []string{"sk-owner", "owner-claude-token", "ghp-owner"} {
			if strings.Contains(string(f.Content), leak) {
				t.Fatalf("%s carries the owner's %q", f.Path, leak)
			}
		}
	}
	if _, err := s.sandboxToken(t.Context(), stored); err == nil {
		t.Fatal("a clean sandbox was given a sandbox token")
	}
}

func TestCleanSandboxesReachOnlyTheMetadataRoutesThatHoldNoCredentials(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	owner := ownerWithEverything(t, s)
	rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbclean", Name: "clean-agent", NodeID: "node", State: api.SandboxRunning, Size: "small", CreatedAt: time.Now(), UserID: owner.ID, Clean: true}}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	registered := map[string]bool{}
	for _, route := range registeredRoutes(t) {
		if route.guard != "meta" {
			continue
		}
		registered[route.pattern] = true
		if cleanMetaRoutes[route.pattern] {
			continue
		}
		method, path, _ := strings.Cut(route.pattern, " ")
		path = strings.NewReplacer("{rid}", "x", "{lid}", "x", "{field}", "x", "{id}", "x").Replace(path)
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer nodetoken")
		req.Header.Set(api.HeaderSandbox, "sbclean")
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "clean sandbox") {
			t.Errorf("%s answered a clean sandbox with %d %s; add it to cleanMetaRoutes only if it hands out none of the owner's credentials", route.pattern, res.Code, res.Body)
		}
	}
	for pattern := range cleanMetaRoutes {
		if !registered[pattern] {
			t.Errorf("cleanMetaRoutes lists %s, which is not a metadata route", pattern)
		}
	}
	req := httptest.NewRequest("GET", "/api/v1/meta/self", nil)
	req.Header.Set("Authorization", "Bearer nodetoken")
	req.Header.Set(api.HeaderSandbox, "sbclean")
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("a clean sandbox cannot read itself: %d %s", res.Code, res.Body)
	}
}

func TestCleanSandboxesStayCleanThroughTemplatesAndForks(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addWorker(t, s, "node", 65536, api.FeatureFork, api.FeatureTemplate)
	src := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbcleansrc", Name: "agent-base", NodeID: "node", State: api.SandboxStopped, Size: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 30, Repos: []string{}, CreatedAt: time.Now(), UserID: alice.ID, Clean: true}}
	if err := s.store.CreateSandbox(t.Context(), src); err != nil {
		t.Fatal(err)
	}
	addSizedSandbox(t, s, alice.ID, "sbnormal", "node", api.SandboxStopped)

	saveTemplate(t, s, token, `{"name":"agent","sandbox":"sbcleansrc"}`)
	if tpl := waitTemplate(t, s, token, "agent", 1); !tpl.Clean {
		t.Fatalf("a template saved from a clean sandbox is not clean: %+v", tpl)
	}
	res := callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"agent","name":"agent-1"}`)
	if res.Code != http.StatusCreated {
		t.Fatalf("create from the clean template: %d %s", res.Code, res.Body)
	}
	if sb := decode[api.Sandbox](t, res); !sb.Clean {
		t.Fatalf("a sandbox from a clean template is not clean: %+v", sb)
	}

	fork, err := s.forkSandbox(t.Context(), src, "agent-fork", alice, "")
	if err != nil {
		t.Fatal(err)
	}
	if !fork.Clean {
		t.Fatal("a fork of a clean sandbox is not clean")
	}

	saveTemplate(t, s, token, `{"name":"normal","sandbox":"sbnormal"}`)
	waitTemplate(t, s, token, "normal", 1)
	if res := callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"normal","clean":true}`); res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "clean sandbox") {
		t.Fatalf("a clean sandbox was made from a template that holds the owner's credentials: %d %s", res.Code, res.Body)
	}
}

func TestCleanSandboxesCannotBecomeAdminSandboxesOrGetLogins(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbclean", Name: "clean-agent", NodeID: "node", State: api.SandboxStopped, Size: "small", CreatedAt: time.Now(), UserID: alice.ID, Clean: true}}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	if res := callBody(s, "PATCH", "/api/v1/sandboxes/sbclean", token, `{"admin":true}`); res.Code != http.StatusBadRequest {
		t.Fatalf("a clean sandbox was made an admin sandbox: %d %s", res.Code, res.Body)
	}
	if got, _ := s.store.Sandbox(t.Context(), "sbclean"); got.Admin {
		t.Fatal("the admin flag was stored")
	}
	if err := s.checkGrantable(t.Context(), alice.ID, []string{"sbclean"}); err == nil {
		t.Fatal("a saved login could be granted to a clean sandbox")
	}
}
