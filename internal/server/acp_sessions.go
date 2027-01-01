package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	engineTerminal         = "terminal"
	engineACP              = "acp"
	acpStartTimeout        = 170 * time.Second
	acpStartWaitSeconds    = 150
	exitACPNotRunning      = 3
	acpSwitchStopAndResume = 40 * time.Second
)

type acpStartRequest struct {
	Cwd            string          `json:"cwd"`
	Prompt         string          `json:"prompt,omitempty"`
	MessageID      string          `json:"messageId,omitempty"`
	Model          string          `json:"model,omitempty"`
	SubagentModel  string          `json:"subagentModel,omitempty"`
	PermissionMode string          `json:"permissionMode,omitempty"`
	Resume         string          `json:"resume,omitempty"`
	Placeholder    json.RawMessage `json:"placeholder,omitempty"`
}

func validEngine(engine string) bool {
	return engine == "" || engine == engineTerminal || engine == engineACP
}

func acpStartScript(req acpStartRequest, trustDir string) string {
	raw, _ := json.Marshal(req)
	return fmt.Sprintf(`[ -d %[1]s ] || { echo "folder %[1]s does not exist" >&2; exit %[2]d; }
%[3]sprintf %%s '%[4]s' | base64 -d | ent-agent acp start --wait %[5]d`, trustDir, exitFolderMissing, projectTrustScript(trustDir), base64.StdEncoding.EncodeToString(raw), acpStartWaitSeconds)
}

func (s *Server) startACPSession(ctx context.Context, sandboxID string, req acpStartRequest) (string, error) {
	sctx, cancel := context.WithTimeout(ctx, acpStartTimeout)
	defer cancel()
	var out limitedBuffer
	out.limit = 64 << 10
	trustDir := shellQuote(req.Cwd)
	code, err := s.runInSandbox(sctx, sandboxID, acpStartScript(req, trustDir), &out)
	switch {
	case code == exitFolderMissing:
		return "", failWith(http.StatusBadRequest, "folder "+req.Cwd+" does not exist")
	case code == exitSessionRunning:
		return "", failWith(http.StatusConflict, "this session is already running")
	case err != nil:
		return "", failWith(http.StatusBadGateway, "could not start Claude over ACP: "+err.Error())
	case code == 2:
		return "", failWith(http.StatusBadGateway, "this sandbox's agent is too old for the ACP engine; it updates itself shortly")
	case code != 0:
		return "", failWith(http.StatusBadGateway, "could not start Claude over ACP: "+clip(strings.TrimSpace(out.String()), 300))
	}
	line := bytes.TrimSpace(out.Bytes())
	if i := bytes.LastIndexByte(line, '\n'); i >= 0 {
		line = line[i+1:]
	}
	var started struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(line, &started) != nil || !sessionIDPattern.MatchString(started.SessionID) {
		return "", failWith(http.StatusBadGateway, "unexpected answer from the sandbox agent: "+clip(string(line), 200))
	}
	return started.SessionID, nil
}

func (s *Server) sessionEngine(ctx context.Context, rec store.SandboxRecord, sid string) string {
	return s.listedSession(ctx, rec, sid).Engine
}

func (s *Server) interruptACP(w http.ResponseWriter, r *http.Request, rec store.SandboxRecord, sid string) bool {
	if s.sessionEngine(r.Context(), rec, sid) != engineACP {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	code, err := s.runInSandbox(ctx, rec.ID, "ent-agent acp cancel "+sid, io.Discard)
	switch {
	case code == exitACPNotRunning:
		writeError(w, http.StatusConflict, "this session isn't running")
		return true
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
		return true
	}
	if sess, err := s.store.SessionByClaude(context.WithoutCancel(r.Context()), rec.ID, sid); err == nil {
		s.pauseAfterStop(context.WithoutCancel(r.Context()), sess)
	}
	s.sessionsChanged(rec.ID)
	w.WriteHeader(http.StatusNoContent)
	return true
}

func (s *Server) promptACP(w http.ResponseWriter, r *http.Request, rec store.SandboxRecord, sid string) bool {
	if s.sessionEngine(r.Context(), rec, sid) != engineACP {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	out, err := s.sandboxOutput(ctx, rec.ID, "ent-agent acp prompt "+sid, 1<<18)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return true
	}
	var prompt api.SessionPrompt
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &prompt); err != nil {
		writeError(w, http.StatusBadGateway, "unexpected answer from the sandbox agent")
		return true
	}
	if prompt.Options == nil {
		prompt.Options = []api.SessionPromptOption{}
	}
	writeJSON(w, http.StatusOK, prompt)
	return true
}

func (s *Server) keysACP(w http.ResponseWriter, r *http.Request, rec store.SandboxRecord, sid string, keys []string) bool {
	if s.sessionEngine(r.Context(), rec, sid) != engineACP {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	script := "ent-agent acp keys " + sid
	for _, key := range keys {
		script += " " + shellQuote(key)
	}
	code, err := s.runInSandbox(ctx, rec.ID, script, io.Discard)
	switch {
	case code == exitACPNotRunning:
		writeError(w, http.StatusConflict, "this session isn't running")
	case code != 0 && err == nil:
		writeError(w, http.StatusConflict, "that question is no longer open")
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		s.sessionsChanged(rec.ID)
		w.WriteHeader(http.StatusNoContent)
	}
	return true
}

func acpStopScript(sid string, forget bool) string {
	if forget {
		return "ent-agent acp stop --forget " + sid + " >/dev/null 2>&1\n"
	}
	return "ent-agent acp stop " + sid + " >/dev/null 2>&1\n"
}

func (s *Server) handleSetSessionEngine(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	var in api.SessionEngine
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch in.Engine {
	case engineTerminal:
		ctx, cancel := context.WithTimeout(r.Context(), acpSwitchStopAndResume)
		defer cancel()
		if _, err := s.runInSandbox(ctx, rec.ID, acpStopScript(sid, true), io.Discard); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		s.sessionsChanged(rec.ID)
		s.resumeSession(ctx, w, rec.ID, sid, "")
	case engineACP:
		if found, err := s.store.SessionByClaude(r.Context(), rec.ID, sid); err == nil && found.ClaudeUserID != "" {
			writeError(w, http.StatusBadRequest, guestNeedsTerminal)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), acpStartTimeout)
		defer cancel()
		if _, err := s.runInSandbox(ctx, rec.ID, stopSessionScript(sid), io.Discard); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		cwd := sandboxHome
		if found, err := s.store.SessionByClaude(ctx, rec.ID, sid); err == nil && found.Cwd != "" {
			cwd = found.Cwd
		}
		if listed := s.listedSession(ctx, rec, sid); listed.Cwd != "" {
			cwd = listed.Cwd
		}
		if _, err := s.startACPSession(ctx, rec.ID, acpStartRequest{Cwd: cwd, Resume: sid}); err != nil {
			writeFailure(w, err)
			return
		}
		s.sessionsChanged(rec.ID)
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, http.StatusBadRequest, "engine must be terminal or acp")
	}
}

func (s *Server) listedSession(ctx context.Context, rec store.SandboxRecord, sid string) api.ClaudeSession {
	for _, session := range s.sessionCache.peek(rec.ID) {
		if session.ID == sid {
			return session
		}
	}
	return api.ClaudeSession{}
}

func (c *listingCache[T]) peek(sandboxID string) []T {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[sandboxID]
	if !ok || !e.hasData {
		return nil
	}
	return slices.Clone(e.items)
}
