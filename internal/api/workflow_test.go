package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func workflowStep(t *testing.T) string {
	t.Helper()
	_, body, ok := strings.Cut(GitHubWorkflow, "        run: |\n")
	if !ok {
		t.Fatal("workflow has no run step")
	}
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		lines = append(lines, strings.TrimPrefix(line, "          "))
	}
	return strings.ReplaceAll(strings.Join(lines, "\n"), "sleep 15", "sleep 0.01")
}

type fakeBat struct {
	fired      []byte
	skip       bool
	statusDown bool
	run        string
}

func (f *fakeBat) serve(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			f.fired, _ = io.ReadAll(r.Body)
			if f.skip {
				io.WriteString(w, `{"skipped":true}`)
				return
			}
			io.WriteString(w, `{"statusUrl":"`+srv.URL+`/status"}`)
		case f.statusDown:
			http.Error(w, "gone", http.StatusNotFound)
		default:
			io.WriteString(w, f.run)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runWorkflowStep(t *testing.T, f *fakeBat, secret bool) (string, string, int) {
	t.Helper()
	srv := f.serve(t)
	dir := t.TempDir()
	event := filepath.Join(dir, "event.json")
	os.WriteFile(event, []byte(`{"compare":"https://github.com/o/r/compare/a...b","head_commit":{"message":"Fix the price","url":"https://github.com/o/r/commit/b","author":{"name":"Ada"}}}`), 0o600)
	summary := filepath.Join(dir, "summary.md")
	cmd := exec.Command("bash", "-e", "-o", "pipefail", "-c", workflowStep(t))
	cmd.Env = append(os.Environ(), "GITHUB_EVENT_PATH="+event, "GITHUB_STEP_SUMMARY="+summary, "GITHUB_SHA=b", "GITHUB_REF=refs/heads/main", "GITHUB_REPOSITORY=o/r", "GITHUB_ACTOR=ada")
	if secret {
		cmd.Env = append(cmd.Env, "BAT_TRIGGER_URL="+srv.URL+"/hooks/x")
	} else {
		cmd.Env = append(cmd.Env, "BAT_TRIGGER_URL=")
	}
	out, _ := cmd.CombinedOutput()
	written, _ := os.ReadFile(summary)
	return string(out), string(written), cmd.ProcessState.ExitCode()
}

func TestWorkflowPassesOnPass(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	f := &fakeBat{run: `{"status":"finished","outcome":"pass","summary":"Price shows 42 kr","sessionUrl":"https://bat/s/1"}`}
	_, summary, code := runWorkflowStep(t, f, true)
	if code != 0 || !strings.Contains(summary, "### båt: pass") || !strings.Contains(summary, "https://bat/s/1") {
		t.Fatalf("exit %d, summary %q", code, summary)
	}
	var payload map[string]any
	if err := json.Unmarshal(f.fired, &payload); err != nil {
		t.Fatalf("payload %s: %v", f.fired, err)
	}
	commit, _ := payload["head_commit"].(map[string]any)
	if payload["sha"] != "b" || payload["repository"] != "o/r" || commit["message"] != "Fix the price" || commit["author"] != "Ada" {
		t.Fatalf("payload %s", f.fired)
	}
}

func TestWorkflowFailsOnFail(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	_, summary, code := runWorkflowStep(t, &fakeBat{run: `{"status":"finished","outcome":"fail","summary":"Price shows 10 kr"}`}, true)
	if code == 0 || !strings.Contains(summary, "### båt: fail") {
		t.Fatalf("exit %d, summary %q", code, summary)
	}
}

func TestWorkflowSaysWhenACommitWentUntested(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	out, summary, code := runWorkflowStep(t, &fakeBat{skip: true}, true)
	if code != 0 || !strings.Contains(out, "::warning::") || !strings.Contains(summary, "not tested") {
		t.Fatalf("exit %d, out %q, summary %q", code, out, summary)
	}
}

func TestWorkflowGivesUpWhenTheStatusStopsAnswering(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	out, _, code := runWorkflowStep(t, &fakeBat{statusDown: true}, true)
	if code == 0 || !strings.Contains(out, "::error::") {
		t.Fatalf("exit %d, out %q", code, out)
	}
}

func TestWorkflowExplainsAMissingSecret(t *testing.T) {
	out, _, code := runWorkflowStep(t, &fakeBat{}, false)
	if code == 0 || !strings.Contains(out, "repository secret "+TriggerSecretName) {
		t.Fatalf("exit %d, out %q", code, out)
	}
}
