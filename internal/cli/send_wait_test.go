package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

func TestCtrlCWhileWaitingForAReplySaysClaudeStillAnswers(t *testing.T) {
	loggedOut(t)
	const sid = "15a38328-e914-4952-894d-5a70414db7a5"
	released := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/sandboxes/mossy-oak":
			json.NewEncoder(w).Encode(api.Sandbox{ID: "sb1", Name: "mossy-oak", State: api.SandboxRunning})
		case strings.HasSuffix(r.URL.Path, "/sessions") && r.Method == http.MethodGet:
			json.NewEncoder(w).Encode([]api.ClaudeSession{{ID: sid, SandboxID: "sb1", SandboxName: "mossy-oak"}})
		case strings.HasSuffix(r.URL.Path, "/messages"):
			select {
			case <-r.Context().Done():
			case <-released:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer close(released)
	t.Setenv("ENT_URL", srv.URL)
	t.Setenv("ENT_SANDBOX_ID", "")
	t.Setenv("ENT_TOKEN", "ent_test")

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	cmd := sessionSendCmd()
	cmd.SetArgs([]string{"-s", "mossy-oak", "--wait", "15a3", "what is left?"})
	cmd.SetContext(ctx)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	err = cmd.Execute()
	w.Close()
	os.Stderr = stderr
	out, _ := io.ReadAll(r)
	if err == nil || !strings.Contains(string(out), "stopped waiting; Claude still answers your message (ent sessions 15a38328 opens the session)") {
		t.Fatalf("err = %v, stderr:\n%s", err, out)
	}
}

func TestCtrlCWhileWaitingForARoutineRunSaysItKeepsGoing(t *testing.T) {
	loggedOut(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.Run{ID: "run1", Status: api.RunRunning})
	}))
	defer srv.Close()
	t.Setenv("ENT_URL", srv.URL)
	t.Setenv("ENT_SANDBOX_ID", "")
	t.Setenv("ENT_TOKEN", "ent_test")

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	cmd := routineRunCmd()
	cmd.SetArgs([]string{"--wait", "nightly"})
	cmd.SetContext(ctx)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	err = cmd.Execute()
	w.Close()
	os.Stderr = stderr
	out, _ := io.ReadAll(r)
	if err == nil || !strings.Contains(string(out), "stopped waiting; run run1 keeps going without you (ent routine runs nightly shows it)") {
		t.Fatalf("err = %v, stderr:\n%s", err, out)
	}
}

func TestSendWaitThatTimesOutSaysSoAndFails(t *testing.T) {
	loggedOut(t)
	const sid = "15a38328-e914-4952-894d-5a70414db7a5"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/sandboxes/mossy-oak":
			json.NewEncoder(w).Encode(api.Sandbox{ID: "sb1", Name: "mossy-oak", State: api.SandboxRunning})
		case strings.HasSuffix(r.URL.Path, "/sessions") && r.Method == http.MethodGet:
			json.NewEncoder(w).Encode([]api.ClaudeSession{{ID: sid, SandboxID: "sb1", SandboxName: "mossy-oak"}})
		case strings.HasSuffix(r.URL.Path, "/messages"):
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(api.SendResult{Message: &api.Message{ID: "m1", Status: api.MessageDelivered}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("ENT_URL", srv.URL)
	t.Setenv("ENT_SANDBOX_ID", "")
	t.Setenv("ENT_TOKEN", "ent_test")

	cmd := sessionSendCmd()
	cmd.SetArgs([]string{"-s", "mossy-oak", "--wait", "--timeout", "5s", "15a3", "what is left?"})
	cmd.SetContext(context.Background())
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, stdout := os.Stderr, os.Stdout
	os.Stderr = w
	os.Stdout = w
	err = cmd.Execute()
	w.Close()
	os.Stderr, os.Stdout = stderr, stdout
	out, _ := io.ReadAll(r)
	if code, ok := err.(exitError); !ok || code != 1 || !strings.Contains(string(out), "no reply yet, so it stopped waiting; Claude is still on it (ent sessions 15a38328 opens the session)") {
		t.Fatalf("err = %v, output:\n%s", err, out)
	}
}

func TestFoldsABurstOfSkippedRunsIntoOneRow(t *testing.T) {
	runs := []api.Run{
		{ID: "1", Status: api.RunSkipped, Reason: "busy"},
		{ID: "2", Status: api.RunSkipped, Reason: "busy"},
		{ID: "3", Status: api.RunSkipped, Reason: "busy"},
		{ID: "4", Status: api.RunSucceeded},
		{ID: "5", Status: api.RunSkipped, Reason: "busy"},
		{ID: "6", Status: api.RunSkipped, Reason: "paused"},
	}
	var got []string
	for _, entry := range foldSkippedRuns(runs) {
		got = append(got, fmt.Sprintf("%s:%d", entry.run.ID, entry.alsoSkipped))
	}
	if strings.Join(got, " ") != "1:2 4:0 5:0 6:0" {
		t.Fatalf("folded = %v", got)
	}
}

func TestAMessageIsOnlyCalledQueuedWhenClaudeIsMidTurn(t *testing.T) {
	cases := []struct {
		session api.ClaudeSession
		want    string
	}{
		{api.ClaudeSession{Running: true, Working: true}, "queued: Claude gets it, with anything else queued, when its turn ends"},
		{api.ClaudeSession{Running: true}, "sent to Claude"},
		{api.ClaudeSession{}, "sent: Claude resumes the session to answer it"},
	}
	for _, c := range cases {
		if got := sentMessageStatus(api.MessagePending, c.session); got != c.want {
			t.Errorf("running %v working %v: %q, want %q", c.session.Running, c.session.Working, got, c.want)
		}
	}
}

func TestInterruptingAnIdleSessionSaysThereWasNothingToInterrupt(t *testing.T) {
	loggedOut(t)
	const sid = "15a38328-e914-4952-894d-5a70414db7a5"
	for _, working := range []bool{false, true} {
		posted := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/api/v1/sandboxes/mossy-oak":
				json.NewEncoder(w).Encode(api.Sandbox{ID: "sb1", Name: "mossy-oak", State: api.SandboxRunning})
			case strings.HasSuffix(r.URL.Path, "/sessions") && r.Method == http.MethodGet:
				json.NewEncoder(w).Encode([]api.ClaudeSession{{ID: sid, SandboxID: "sb1", SandboxName: "mossy-oak", Running: true, Working: working}})
			case r.Method == http.MethodPost:
				posted++
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Setenv("ENT_URL", srv.URL)
		t.Setenv("ENT_SANDBOX_ID", "")
		t.Setenv("ENT_TOKEN", "ent_test")
		cmd := sessionActionCmd("interrupt <session-id>...", nil, "", "interrupted %s", (*client.Client).InterruptSession)
		cmd.SetArgs([]string{"-s", "mossy-oak", "15a3"})
		cmd.SetContext(context.Background())
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		if want := map[bool]int{false: 0, true: 1}[working]; posted != want {
			t.Errorf("working %v: %d interrupts sent, want %d", working, posted, want)
		}
	}
}
