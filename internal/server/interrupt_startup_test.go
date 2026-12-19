package server

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
)

type shellAgent struct {
	home    string
	mu      sync.Mutex
	scripts []string
}

func (a *shellAgent) serve(stream net.Conn) {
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
	cmd := exec.Command("bash", "-c", req.Exec.Shell)
	cmd.Env = append(cmd.Environ(), "HOME="+a.home)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	code := 0
	if err := cmd.Run(); err != nil {
		code = 1
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		}
	}
	frames := agentproto.NewFrameWriter(stream)
	if stdout.Len() > 0 {
		frames.Write(agentproto.FrameStdout, stdout.Bytes())
	}
	frames.WriteJSON(agentproto.FrameExit, agentproto.ExitStatus{Code: code})
}

func (a *shellAgent) sentKeys() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, script := range a.scripts {
		if strings.Contains(script, "send-keys") {
			return true
		}
	}
	return false
}

func TestInterruptRefusesASessionAskingBeforeItStarts(t *testing.T) {
	x := newStartupTmux(t)
	pane := x.pane("ent-" + sid[:8])
	x.placeholder(sid, askingPlaceholder(sid, pane, time.Now()))

	s := newTestServer(t)
	if err := s.store.CreateNode(t.Context(), api.Node{ID: "node1", Name: "node1", Info: api.NodeInfo{Arch: "amd64"}, CreatedAt: time.Now()}, "hash"); err != nil {
		t.Fatal(err)
	}
	agent := &shellAgent{home: x.home}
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
	alice := addUser(t, s, "alice", false)
	rec := runningSandbox(t, s, alice, "node1")

	res := callBody(s, "POST", "/api/v1/sandboxes/"+rec.ID+"/sessions/"+sid+"/interrupt", userToken(t, s, alice), "")
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "asking a question before it starts") {
		t.Fatalf("interrupt while Claude asks before it starts: %d %s", res.Code, res.Body.String())
	}
	if agent.sentKeys() {
		t.Fatal("interrupt sent Escape to the startup question, which answers it as continue without and starts Claude")
	}
}
