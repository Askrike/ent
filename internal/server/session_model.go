package server

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
	"github.com/Askrike/ent/internal/tuipane"
)

const fallbackSessionModel = "claude-opus-5-5"

var modelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

type sessionModelSetting struct {
	Model         *string `json:"model"`
	SubagentModel string  `json:"subagentModel,omitempty"`
}

func validModel(model string) bool {
	return model == "" || modelPattern.MatchString(model)
}

func (s *Server) defaultSessionModel(ctx context.Context, userID string) string {
	var setting sessionModelSetting
	s.userSetting(ctx, userID, "sessionModel", &setting)
	if setting.Model == nil {
		return fallbackSessionModel
	}
	return *setting.Model
}

func (s *Server) defaultSubagentModel(ctx context.Context, userID string) string {
	var setting sessionModelSetting
	s.userSetting(ctx, userID, "sessionModel", &setting)
	return setting.SubagentModel
}

func (s *Server) sessionSubagentModel(ctx context.Context, sandboxID, claudeID string) string {
	rec, err := s.store.SessionByClaude(ctx, sandboxID, claudeID)
	if err != nil {
		return ""
	}
	return rec.SubagentModel
}

func (s *Server) handleSetSessionSubagentModel(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	if !sessionIDPattern.MatchString(sid) {
		writeError(w, http.StatusBadRequest, "invalid session id")
		return
	}
	var in api.SessionModel
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Model = strings.TrimSpace(in.Model)
	if !validModel(in.Model) {
		writeError(w, http.StatusBadRequest, "invalid model")
		return
	}
	ctx := r.Context()
	reg, err := s.store.EnsureSession(ctx, store.SessionRecord{ID: newSessionKey(), ClaudeID: sid, UserID: rec.UserID, SandboxID: rec.ID})
	if err == nil {
		err = s.store.SetSessionSubagentModel(ctx, reg.ID, in.Model)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.sessionsChanged(rec.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetSessionModel(w http.ResponseWriter, r *http.Request) {
	var req api.SessionModelSettings
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Model = strings.TrimSpace(req.Model)
	subagentModel := s.defaultSubagentModel(r.Context(), currentUserID(r))
	if req.SubagentModel != nil {
		subagentModel = strings.TrimSpace(*req.SubagentModel)
	}
	if !validModel(req.Model) || !validModel(subagentModel) {
		writeError(w, http.StatusBadRequest, "invalid model")
		return
	}
	req.SubagentModel = &subagentModel
	if err := s.setUserSetting(r.Context(), currentUserID(r), "sessionModel", sessionModelSetting{Model: &req.Model, SubagentModel: subagentModel}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleSessionModel(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	var in api.SessionModel
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Model = strings.TrimSpace(in.Model)
	if in.Model == "" || !validModel(in.Model) {
		writeError(w, http.StatusBadRequest, "a valid model is required")
		return
	}
	switching := s.modelSwitchLock(rec.ID, sid)
	switching.Lock()
	held := true
	defer func() {
		if held {
			switching.Unlock()
		}
	}()
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	pane, ok := s.livePane(ctx, w, rec.ID, sid)
	if !ok {
		return
	}
	screen, err := s.sandboxOutput(ctx, rec.ID, colourCaptureScript(pane), paneScreenLimit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if waitsForAnswer(colourScreenPrompt(screen)) {
		writeError(w, http.StatusConflict, "Claude is waiting for an answer; answer it first, then switch the model")
		return
	}
	draft, boxShown := tuipane.InputDraft(screen)
	if !boxShown {
		writeError(w, http.StatusConflict, "Claude's terminal has a menu open; close it first, then switch the model")
		return
	}
	script := tmuxPasteScript(pane, "/model "+in.Model)
	if draft != "" {
		script = tmuxKeysScript(pane, clearDraftKeys(draft)) + script
	}
	if _, err := s.runInSandbox(ctx, rec.ID, script, io.Discard); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	confirm := s.awaitCommandTaken(ctx, rec.ID, pane)
	if draft != "" {
		held = false
		go func() {
			defer switching.Unlock()
			s.restoreDraft(context.WithoutCancel(ctx), rec.ID, pane, draft)
		}()
	}
	writeJSON(w, http.StatusOK, api.SessionModelChange{Model: in.Model, Confirm: confirm})
}

func (s *Server) restoreDraft(ctx context.Context, sandboxID, pane, draft string) {
	ctx, cancel := context.WithTimeout(ctx, draftRestoreWithin)
	defer cancel()
	emptyPolls := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(draftRestorePoll):
		}
		now, ok := s.paneDraft(ctx, sandboxID, pane)
		if !ok {
			emptyPolls = 0
			continue
		}
		if now != "" {
			return
		}
		if emptyPolls++; emptyPolls >= draftRestoreSteadyPolls {
			s.runInSandbox(ctx, sandboxID, tmuxInsertScript(pane, draft), io.Discard)
			return
		}
	}
}

func (s *Server) modelSwitchLock(sandboxID, sessionID string) *sync.Mutex {
	lock, _ := s.modelSwitches.LoadOrStore(sandboxID+"/"+sessionID, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

func (s *Server) awaitCommandTaken(ctx context.Context, sandboxID, pane string) bool {
	deadline := time.Now().Add(commandTakenWithin)
	var takenAt time.Time
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(commandTakenPoll):
		}
		screen, err := s.sandboxOutput(ctx, sandboxID, colourCaptureScript(pane), paneScreenLimit)
		if err != nil {
			continue
		}
		if waitsForAnswer(colourScreenPrompt(screen)) {
			return true
		}
		if draft, ok := tuipane.InputDraft(screen); ok && draft == "" {
			if takenAt.IsZero() {
				takenAt = time.Now()
			}
			if time.Since(takenAt) >= confirmOpensWithin {
				return false
			}
		}
	}
	return false
}

const (
	commandTakenPoll        = 250 * time.Millisecond
	commandTakenWithin      = 3 * time.Second
	confirmOpensWithin      = time.Second
	draftRestorePoll        = 700 * time.Millisecond
	draftRestoreSteadyPolls = 2
	draftRestoreWithin      = 2 * time.Minute
)

func waitsForAnswer(prompt api.SessionPrompt) bool {
	return len(prompt.Options) > 0 || prompt.Input
}
