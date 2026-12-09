package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

const (
	hookBodyLimit           = 256 << 10
	triggerPromptLimit      = 32 << 10
	triggerNameRule         = "trigger names may contain lowercase letters, digits and dashes (max 40) and need at least one letter"
	triggerRunNotFound      = "run not found"
	triggerCleanupChoices   = "cleanup must be stop, delete or keep"
	triggerTargetChoices    = "target must be fork, sandbox or template"
	triggerConcurrencyRules = "concurrency must be skip or parallel"
)

func (s *Server) triggerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /hooks/{token}", s.handleHook)
	mux.HandleFunc("GET /hooks/{token}/runs/{run}", s.handleHookRun)
	mux.HandleFunc("GET /api/v1/triggers", s.auth(s.handleListTriggers))
	mux.HandleFunc("POST /api/v1/triggers", s.auth(s.handleCreateTrigger))
	mux.HandleFunc("GET /api/v1/triggers/{id}", s.auth(s.handleGetTrigger))
	mux.HandleFunc("PATCH /api/v1/triggers/{id}", s.auth(s.handleUpdateTrigger))
	mux.HandleFunc("DELETE /api/v1/triggers/{id}", s.auth(s.handleDeleteTrigger))
	mux.HandleFunc("POST /api/v1/triggers/{id}/rotate", s.auth(s.handleRotateTrigger))
	mux.HandleFunc("POST /api/v1/triggers/{id}/run", s.auth(s.handleRunTrigger))
	mux.HandleFunc("GET /api/v1/triggers/{id}/runs", s.auth(s.handleListTriggerRuns))
	mux.HandleFunc("GET /api/v1/triggers/{id}/runs/{run}", s.auth(s.handleGetTriggerRun))
	mux.HandleFunc("POST /api/v1/meta/trigger-report", s.meta(s.handleMetaTriggerReport))
}

func (s *Server) triggerView(ctx context.Context, t api.Trigger) api.Trigger {
	t.GitHubWorkflow = api.GitHubWorkflow
	runs, err := s.store.TriggerRuns(ctx, t.ID, 20)
	if err != nil {
		return t
	}
	for _, run := range runs {
		if run.Status != api.TriggerRunSkipped {
			last := s.runView(run)
			t.LastRun = &last
			break
		}
	}
	return t
}

func (s *Server) lookupTrigger(w http.ResponseWriter, r *http.Request) (api.Trigger, bool) {
	ctx := r.Context()
	p := principalFrom(ctx)
	ref := r.PathValue("id")
	t, err := s.store.Trigger(ctx, ref)
	if err == nil && (t.UserID == p.user.ID || p.admin()) {
		return t, true
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return t, false
	}
	t, err = s.store.TriggerByName(ctx, p.user.ID, ref)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("trigger %q not found", ref))
		return t, false
	}
	return t, true
}

func (s *Server) handleListTriggers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := principalFrom(ctx)
	userID := p.user.ID
	if p.admin() {
		userID = ""
	}
	triggers, err := s.store.ListTriggers(ctx, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range triggers {
		triggers[i] = s.triggerView(ctx, triggers[i])
	}
	writeJSON(w, http.StatusOK, triggers)
}

func (s *Server) handleGetTrigger(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lookupTrigger(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.triggerView(r.Context(), t))
}

func normalizeTriggerName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !validSandboxName(name) {
		return "", failWith(http.StatusBadRequest, triggerNameRule)
	}
	return name, nil
}

func oneOf(value, fallback, rule string, allowed ...string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback, nil
	}
	for _, a := range allowed {
		if value == a {
			return value, nil
		}
	}
	return "", failWith(http.StatusBadRequest, rule)
}

func validateTriggerSettings(t *api.Trigger) error {
	t.Prompt = strings.TrimSpace(t.Prompt)
	if t.Prompt == "" {
		return failWith(http.StatusBadRequest, "write what Claude should do when the trigger fires")
	}
	if len(t.Prompt) > triggerPromptLimit {
		return failWith(http.StatusBadRequest, "prompt is too long")
	}
	if strings.TrimSpace(t.Cwd) != "" {
		cwd, err := sessionFolder(t.Cwd)
		if err != nil {
			return failWith(http.StatusBadRequest, err.Error())
		}
		t.Cwd = cwd
	}
	t.Model = strings.TrimSpace(t.Model)
	if !validModel(t.Model) {
		return failWith(http.StatusBadRequest, "invalid model")
	}
	var err error
	if t.Cleanup, err = oneOf(t.Cleanup, api.TriggerCleanupStop, triggerCleanupChoices, api.TriggerCleanupStop, api.TriggerCleanupDelete, api.TriggerCleanupKeep); err != nil {
		return err
	}
	if t.Concurrency, err = oneOf(t.Concurrency, api.TriggerConcurrencySkip, triggerConcurrencyRules, api.TriggerConcurrencySkip, api.TriggerConcurrencyParallel); err != nil {
		return err
	}
	if t.MaxRunsPerDay < 0 || t.MaxRunsPerDay > api.TriggerMaxRunsPerDayLimit {
		return failWith(http.StatusBadRequest, fmt.Sprintf("max runs per day must be between 0 (no limit) and %d", api.TriggerMaxRunsPerDayLimit))
	}
	return nil
}

func (s *Server) claimTriggerName(ctx context.Context, userID, requested, exceptID string) (string, error) {
	name, err := normalizeTriggerName(requested)
	if err != nil {
		return "", err
	}
	if taken, err := s.store.TriggerNameTaken(ctx, userID, name, exceptID); err != nil {
		return "", err
	} else if taken {
		return "", failWith(http.StatusConflict, "you already have a trigger named "+name)
	}
	return name, nil
}

func (s *Server) createTrigger(ctx context.Context, req api.CreateTriggerRequest) (api.Trigger, error) {
	p := principalFrom(ctx)
	name, err := s.claimTriggerName(ctx, p.user.ID, req.Name, "")
	if err != nil {
		return api.Trigger{}, err
	}
	fallback := api.TriggerTargetFork
	if strings.TrimSpace(req.Template) != "" {
		fallback = api.TriggerTargetTemplate
	}
	target, err := oneOf(req.Target, fallback, triggerTargetChoices, api.TriggerTargetFork, api.TriggerTargetSandbox, api.TriggerTargetTemplate)
	if err != nil {
		return api.Trigger{}, err
	}
	t := api.Trigger{
		ID:            "tr" + randomID(10),
		Name:          name,
		Source:        api.TriggerSourceWebhook,
		Target:        target,
		Prompt:        req.Prompt,
		Cwd:           req.Cwd,
		Model:         req.Model,
		Cleanup:       req.Cleanup,
		Concurrency:   req.Concurrency,
		MaxRunsPerDay: req.MaxRunsPerDay,
		Enabled:       true,
		UserID:        p.user.ID,
		Owner:         p.user.Login,
		CreatedAt:     time.Now().UTC(),
	}
	if err := s.resolveTriggerTarget(ctx, &t, req); err != nil {
		return api.Trigger{}, err
	}
	if err := validateTriggerSettings(&t); err != nil {
		return api.Trigger{}, err
	}
	token := newTriggerToken()
	if err := s.store.CreateTrigger(ctx, t, hashToken(token)); err != nil {
		return api.Trigger{}, err
	}
	t.URL = s.hookURL(token)
	return t, nil
}

func (s *Server) resolveTriggerTarget(ctx context.Context, t *api.Trigger, req api.CreateTriggerRequest) error {
	if t.Target == api.TriggerTargetTemplate {
		ref := strings.TrimSpace(req.Template)
		if ref == "" {
			return failWith(http.StatusBadRequest, "choose the template each run starts from")
		}
		tpl, err := s.findTemplate(ctx, ref)
		if err != nil {
			return err
		}
		t.TemplateID, t.TemplateName = tpl.ID, tpl.Name
		return nil
	}
	ref := strings.TrimSpace(req.Sandbox)
	if ref == "" {
		return failWith(http.StatusBadRequest, "choose the sandbox the trigger runs in")
	}
	sb, err := s.store.Sandbox(ctx, ref)
	if err != nil || sb.TemplateCopy() || !s.manages(ctx, principalFrom(ctx), sb) {
		return failWith(http.StatusNotFound, "sandbox "+req.Sandbox+" not found")
	}
	t.SandboxID, t.SandboxName = sb.ID, sb.Name
	return nil
}

func (s *Server) handleCreateTrigger(w http.ResponseWriter, r *http.Request) {
	var req api.CreateTriggerRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	t, err := s.createTrigger(r.Context(), req)
	if err != nil {
		writeFailure(w, err)
		return
	}
	t.GitHubWorkflow = api.GitHubWorkflow
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleUpdateTrigger(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lookupTrigger(w, r)
	if !ok {
		return
	}
	var req api.UpdateTriggerRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	if req.Name != nil {
		name, err := s.claimTriggerName(ctx, t.UserID, *req.Name, t.ID)
		if err != nil {
			writeFailure(w, err)
			return
		}
		t.Name = name
	}
	for _, field := range []struct {
		value *string
		into  *string
	}{{req.Prompt, &t.Prompt}, {req.Cwd, &t.Cwd}, {req.Model, &t.Model}, {req.Cleanup, &t.Cleanup}, {req.Concurrency, &t.Concurrency}} {
		if field.value != nil {
			*field.into = *field.value
		}
	}
	if req.MaxRunsPerDay != nil {
		t.MaxRunsPerDay = *req.MaxRunsPerDay
	}
	if req.Enabled != nil {
		t.Enabled = *req.Enabled
	}
	if err := validateTriggerSettings(&t); err != nil {
		writeFailure(w, err)
		return
	}
	if err := s.store.UpdateTrigger(ctx, t); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.triggerView(ctx, t))
}

func (s *Server) handleDeleteTrigger(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lookupTrigger(w, r)
	if !ok {
		return
	}
	s.endActiveRuns(r.Context(), t)
	if err := s.store.DeleteTrigger(r.Context(), t.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRotateTrigger(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lookupTrigger(w, r)
	if !ok {
		return
	}
	token := newTriggerToken()
	if err := s.store.SetTriggerToken(r.Context(), t.ID, hashToken(token)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	t = s.triggerView(r.Context(), t)
	t.URL = s.hookURL(token)
	writeJSON(w, http.StatusOK, t)
}

func readHookBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hookBodyLimit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "the payload is larger than 256 KB")
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	return body, true
}

func (s *Server) handleRunTrigger(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lookupTrigger(w, r)
	if !ok {
		return
	}
	body, ok := readHookBody(w, r)
	if !ok {
		return
	}
	run, err := s.fireTrigger(r.Context(), t, body, "manual run by "+principalFrom(r.Context()).user.Login)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) handleListTriggerRuns(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lookupTrigger(w, r)
	if !ok {
		return
	}
	recs, err := s.store.TriggerRuns(r.Context(), t.ID, triggerRunHistory)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	runs := make([]api.TriggerRun, len(recs))
	for i, rec := range recs {
		runs[i] = s.runView(rec)
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) writeRunOf(w http.ResponseWriter, r *http.Request, t api.Trigger, view func(api.TriggerRun) api.TriggerRun) {
	rec, err := s.store.TriggerRun(r.Context(), r.PathValue("run"))
	if err != nil || rec.TriggerID != t.ID {
		writeError(w, http.StatusNotFound, triggerRunNotFound)
		return
	}
	writeJSON(w, http.StatusOK, view(s.runView(rec)))
}

func fullRunView(run api.TriggerRun) api.TriggerRun {
	return run
}

func publicRunView(run api.TriggerRun) api.TriggerRun {
	return api.TriggerRun{ID: run.ID, Status: run.Status, Outcome: run.Outcome, Summary: run.Summary, Error: run.Error, SessionURL: run.SessionURL, CreatedAt: run.CreatedAt, FinishedAt: run.FinishedAt}
}

func (s *Server) handleGetTriggerRun(w http.ResponseWriter, r *http.Request) {
	t, ok := s.lookupTrigger(w, r)
	if !ok {
		return
	}
	s.writeRunOf(w, r, t, fullRunView)
}

func (s *Server) hookTrigger(w http.ResponseWriter, r *http.Request) (api.Trigger, bool) {
	t, err := s.store.TriggerByTokenHash(r.Context(), hashToken(r.PathValue("token")))
	if err != nil {
		writeError(w, http.StatusNotFound, "unknown hook")
		return t, false
	}
	return t, true
}

func (s *Server) handleHook(w http.ResponseWriter, r *http.Request) {
	t, ok := s.hookTrigger(w, r)
	if !ok {
		return
	}
	body, ok := readHookBody(w, r)
	if !ok {
		return
	}
	run, err := s.fireTrigger(r.Context(), t, body, "")
	if err != nil {
		writeFailure(w, err)
		return
	}
	if run.Status == api.TriggerRunSkipped {
		writeJSON(w, http.StatusOK, api.TriggerFired{Run: run.ID, Skipped: true})
		return
	}
	writeJSON(w, http.StatusAccepted, api.TriggerFired{Run: run.ID, StatusURL: s.hookURL(r.PathValue("token")) + "/runs/" + run.ID})
}

func (s *Server) handleHookRun(w http.ResponseWriter, r *http.Request) {
	t, ok := s.hookTrigger(w, r)
	if !ok {
		return
	}
	s.writeRunOf(w, r, t, publicRunView)
}

func (s *Server) handleMetaTriggerReport(w http.ResponseWriter, r *http.Request) {
	var req api.TriggerReport
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := s.reportTriggerRun(r.Context(), metaSandbox(r).ID, req)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}
