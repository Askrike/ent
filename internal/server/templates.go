package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	templateNameRule   = "template names may contain lowercase letters, digits and dashes (max 40) and need at least one letter"
	templateSetupLimit = 8 << 10
	setupLogLimit      = 4000
	setupTimeout       = 30 * time.Minute
	setupPoll          = 2 * time.Second
)

func (s *Server) templateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/templates", s.sandboxAuth(s.handleListTemplates))
	mux.HandleFunc("POST /api/v1/templates", s.auth(s.handleSaveTemplate))
	mux.HandleFunc("GET /api/v1/templates/{id}", s.sandboxAuth(s.handleGetTemplate))
	mux.HandleFunc("DELETE /api/v1/templates/{id}", s.auth(s.handleDeleteTemplate))
}

func templateCopyName(templateID string, version int) string {
	return fmt.Sprintf("%s.v%d-%s", templateID, version, randomID(4))
}

func (s *Server) findTemplate(ctx context.Context, ref string) (store.TemplateRecord, error) {
	tpl, err := s.lookupTemplate(ctx, ref)
	if err == nil && !s.templateInReach(ctx, principalFrom(ctx), tpl) {
		return tpl, failWith(http.StatusNotFound, fmt.Sprintf("template %q not found: a sandbox can only use templates saved from itself or the sandboxes it created", strings.TrimSpace(ref)))
	}
	return tpl, err
}

func (s *Server) templateInReach(ctx context.Context, p principal, tpl store.TemplateRecord) bool {
	if !p.scoped() {
		return true
	}
	return s.inLineage(ctx, p, tpl.SourceID)
}

func (s *Server) inLineage(ctx context.Context, p principal, sandboxID string) bool {
	if sandboxID == "" {
		return false
	}
	if sandboxID == p.sandboxID {
		return true
	}
	rec, err := s.store.Sandbox(ctx, sandboxID)
	return err == nil && s.manages(ctx, p, rec)
}

func (s *Server) lookupTemplate(ctx context.Context, ref string) (store.TemplateRecord, error) {
	p := principalFrom(ctx)
	ref = strings.TrimSpace(ref)
	tpl, err := s.store.Template(ctx, ref)
	if err == nil && (tpl.UserID == p.user.ID || p.admin()) {
		return tpl, nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return tpl, err
	}
	tpl, err = s.store.TemplateByName(ctx, p.user.ID, strings.ToLower(ref))
	if errors.Is(err, store.ErrNotFound) {
		return tpl, failWith(http.StatusNotFound, fmt.Sprintf("template %q not found", ref))
	}
	return tpl, err
}

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := principalFrom(ctx)
	tpls, err := s.store.ListTemplates(ctx, p.user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]api.Template, 0, len(tpls))
	for _, tpl := range tpls {
		if s.templateInReach(ctx, p, tpl) {
			out = append(out, tpl.Template)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetTemplate(w http.ResponseWriter, r *http.Request) {
	tpl, err := s.findTemplate(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tpl.Template)
}

func (s *Server) handleSaveTemplate(w http.ResponseWriter, r *http.Request) {
	var req api.SaveTemplateRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tpl, err := s.saveTemplate(r.Context(), req)
	if err != nil {
		writeFailure(w, forCaller(r.Context(), err))
		return
	}
	writeJSON(w, http.StatusAccepted, tpl.Template)
}

func (s *Server) saveTemplate(ctx context.Context, req api.SaveTemplateRequest) (store.TemplateRecord, error) {
	p := principalFrom(ctx)
	name := strings.ToLower(strings.TrimSpace(req.Name))
	if !validSandboxName(name) {
		return store.TemplateRecord{}, failWith(http.StatusBadRequest, templateNameRule)
	}
	if strings.TrimSpace(req.Sandbox) == "" {
		return store.TemplateRecord{}, failWith(http.StatusBadRequest, "choose the sandbox to save as a template")
	}
	src, err := s.store.Sandbox(ctx, strings.TrimSpace(req.Sandbox))
	if err != nil || src.TemplateCopy() || !s.manages(ctx, p, src) {
		return store.TemplateRecord{}, failWith(http.StatusNotFound, "sandbox "+req.Sandbox+" not found")
	}
	if err := forkable(src); err != nil {
		return store.TemplateRecord{}, err
	}
	tpl, created, err := s.templateToSave(ctx, p.user.ID, name)
	if err != nil {
		return tpl, err
	}
	discard := func() {
		if created {
			s.store.DeleteTemplate(context.Background(), tpl.ID)
		}
	}
	if tpl.PendingID != "" {
		return tpl, failWith(http.StatusConflict, "template "+name+" is already being saved; wait until it finishes")
	}
	setup := tpl.Setup
	if req.Setup != nil {
		setup = strings.TrimSpace(*req.Setup)
	}
	if len(setup) > templateSetupLimit {
		discard()
		return tpl, failWith(http.StatusBadRequest, "the setup command is longer than 8 KB")
	}
	copyID := "sb" + randomID(10)
	if err := s.store.BeginTemplateSave(ctx, tpl.ID, copyID, src.ID, setup); err != nil {
		if errors.Is(err, store.ErrTemplateBusy) {
			return tpl, failWith(http.StatusConflict, "template "+name+" is already being saved; wait until it finishes")
		}
		discard()
		return tpl, err
	}
	_, err = s.copySandbox(ctx, sandboxCopy{
		id:         copyID,
		src:        src,
		name:       templateCopyName(tpl.ID, tpl.Version+1),
		owner:      p.user,
		size:       sizeOf(src),
		noBoot:     true,
		backingFor: tpl.ID,
	})
	if err != nil {
		s.store.FailTemplateSave(context.Background(), tpl.ID, copyID, tpl.Error)
		discard()
		return tpl, err
	}
	s.publishTemplate(tpl.ID)
	return s.store.Template(ctx, tpl.ID)
}

func (s *Server) templateToSave(ctx context.Context, userID, name string) (store.TemplateRecord, bool, error) {
	tpl, err := s.store.TemplateByName(ctx, userID, name)
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return tpl, false, err
	}
	fresh := store.TemplateRecord{Template: api.Template{ID: "tp" + randomID(10), Name: name, UserID: userID, CreatedAt: time.Now().UTC()}}
	if err := s.store.CreateTemplate(ctx, fresh); errors.Is(err, store.ErrNameTaken) {
		tpl, err = s.store.TemplateByName(ctx, userID, name)
		return tpl, false, err
	} else if err != nil {
		return tpl, false, err
	}
	tpl, err = s.store.Template(ctx, fresh.ID)
	return tpl, true, err
}

func (s *Server) settleTemplateCopy(ctx context.Context, sandboxID string) {
	rec, err := s.store.Sandbox(ctx, sandboxID)
	if err != nil || !rec.TemplateCopy() || rec.State == api.SandboxDeleting {
		return
	}
	tpl, err := s.store.Template(ctx, rec.BackingFor)
	if errors.Is(err, store.ErrNotFound) {
		if rec.State == api.SandboxStopped || rec.State == api.SandboxError {
			s.removeSandbox(ctx, rec, false)
		}
		return
	}
	if err != nil || tpl.PendingID != rec.ID {
		return
	}
	switch rec.State {
	case api.SandboxStopped:
		previous, err := s.store.CommitTemplateSave(ctx, tpl.ID, rec.ID)
		if err != nil {
			return
		}
		if old, err := s.store.Sandbox(ctx, previous); previous != "" && err == nil {
			s.removeSandbox(ctx, old, false)
		}
		s.log.Info("template saved", "template", tpl.Name, "version", tpl.Version+1)
	case api.SandboxError:
		if s.store.FailTemplateSave(ctx, tpl.ID, rec.ID, firstNonEmpty(rec.Error, "copying the disk failed")) != nil {
			return
		}
		s.removeSandbox(ctx, rec, false)
	default:
		return
	}
	s.publishTemplate(tpl.ID)
}

func (s *Server) publishTemplate(id string) {
	tpl, err := s.store.Template(context.Background(), id)
	if err != nil {
		return
	}
	view := tpl.Template
	s.events.Publish(api.Event{Type: "template", Template: &view, UserID: tpl.UserID})
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tpl, err := s.findTemplate(ctx, r.PathValue("id"))
	if err != nil {
		writeFailure(w, err)
		return
	}
	routines, err := s.store.TemplateRoutines(ctx, tpl.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(routines) > 0 {
		writeError(w, http.StatusConflict, fmt.Sprintf("template %s is used by the routine %s; delete that routine first", tpl.Name, strings.Join(routines, ", ")))
		return
	}
	if err := s.store.DeleteTemplate(ctx, tpl.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, id := range []string{tpl.SandboxID, tpl.PendingID} {
		if rec, err := s.store.Sandbox(ctx, id); id != "" && err == nil {
			s.removeSandbox(ctx, rec, false)
		}
	}
	s.events.Publish(api.Event{Type: "template.deleted", Deleted: tpl.ID, UserID: tpl.UserID})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) templateSize(backing store.SandboxRecord, req api.CreateSandboxRequest) (api.Size, error) {
	size := sizeOf(backing)
	if req.Size != "" {
		named, ok := s.cfg.Sizes.ByName(req.Size)
		if !ok {
			return size, failWith(http.StatusBadRequest, fmt.Sprintf("unknown size %q; choose %s", req.Size, s.cfg.Sizes.Choices()))
		}
		size = named
	}
	if problem := s.customSizeRefusal(req); problem != "" {
		return size, failWith(http.StatusBadRequest, problem)
	}
	size = customized(size, req)
	if size.DiskGB < backing.DiskGB {
		size.DiskGB = backing.DiskGB
	}
	if problem := sizeProblem(size); problem != "" {
		return size, failWith(http.StatusBadRequest, problem)
	}
	return size, nil
}

func (s *Server) templateBacking(ctx context.Context, tpl store.TemplateRecord) (store.SandboxRecord, error) {
	if tpl.Version == 0 || tpl.SandboxID == "" {
		return store.SandboxRecord{}, failWith(http.StatusConflict, "template "+tpl.Name+" has no saved version yet")
	}
	backing, err := s.store.Sandbox(ctx, tpl.SandboxID)
	if errors.Is(err, store.ErrNotFound) {
		return backing, failWith(http.StatusConflict, "the disk behind template "+tpl.Name+" is gone (was its worker removed?); save the template again")
	}
	return backing, err
}

func (s *Server) sandboxFromTemplate(ctx context.Context, tpl store.TemplateRecord, req api.CreateSandboxRequest, name string, owner api.User, parentID string) (store.SandboxRecord, error) {
	backing, err := s.templateBacking(ctx, tpl)
	if err != nil {
		return backing, err
	}
	size, err := s.templateSize(backing, req)
	if err != nil {
		return backing, err
	}
	autoStop, err := requestedAutoStop(req.AutoStop)
	if err != nil {
		return backing, failWith(http.StatusBadRequest, err.Error())
	}
	if req.Clean && !backing.Clean {
		return backing, failWith(http.StatusBadRequest, "template "+tpl.Name+" was saved from a sandbox with your credentials, so its disk still holds them: save a template from a clean sandbox instead")
	}
	return s.copySandbox(ctx, sandboxCopy{src: backing, name: name, owner: owner, parentID: parentID, size: size, template: &tpl, tools: req.Tools, node: strings.TrimSpace(req.Node), autoStop: autoStop})
}

func (s *Server) createFromTemplate(w http.ResponseWriter, r *http.Request, req api.CreateSandboxRequest) {
	ctx := r.Context()
	tpl, err := s.findTemplate(ctx, req.From)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if len(req.Repos) > 0 || len(req.Env) > 0 {
		writeError(w, http.StatusBadRequest, "repos and env come from the template; leave them out when creating from one")
		return
	}
	name, ok := s.claimSandboxName(ctx, w, req.Name, s.generateName)
	if !ok {
		return
	}
	p := principalFrom(ctx)
	created, err := s.sandboxFromTemplate(ctx, tpl, req, name, p.user, p.sandboxID)
	if err != nil {
		writeFailure(w, forCaller(ctx, err))
		return
	}
	writeJSON(w, http.StatusCreated, s.sandboxView(created))
}

func (s *Server) startSetup(id string) {
	ctx := context.Background()
	if claimed, err := s.store.ClaimSandboxSetup(ctx, id); err == nil && claimed {
		s.runSetup(ctx, id)
	}
}

func (s *Server) awaitSetup(ctx context.Context, id string) (store.SandboxRecord, error) {
	s.startSetup(id)
	for {
		rec, err := s.store.Sandbox(ctx, id)
		if err != nil {
			return rec, err
		}
		if rec.Setup == nil || rec.Setup.State.Finished() {
			return rec, nil
		}
		select {
		case <-ctx.Done():
			return rec, fmt.Errorf("the setup command of %s did not finish in time", rec.Name)
		case <-time.After(setupPoll):
		}
	}
}

func (s *Server) runSetup(ctx context.Context, id string) {
	s.publishSandbox(id)
	rec, err := s.store.Sandbox(ctx, id)
	if err != nil || rec.Setup == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	log := &tailBuffer{limit: setupLogLimit}
	state := api.SetupDone
	code, err := s.execInSandbox(ctx, id, agentproto.Exec{Shell: rec.Setup.Command, User: "user", Cwd: "/home/user"}, log)
	switch {
	case ctx.Err() != nil:
		state = api.SetupFailed
		fmt.Fprintf(log, "\nsetup timed out after %s", setupTimeout)
	case err != nil:
		state = api.SetupFailed
		fmt.Fprintf(log, "\nsetup could not run: %v", err)
	case code != 0:
		state = api.SetupFailed
		fmt.Fprintf(log, "\nsetup exited with %d", code)
	}
	s.store.FinishSandboxSetup(context.Background(), id, state, strings.TrimSpace(log.String()))
	s.log.Info("template setup finished", "sandbox", rec.Name, "state", state)
	s.publishSandbox(id)
}

func (s *Server) execInSandbox(ctx context.Context, id string, ex agentproto.Exec, out *tailBuffer) (int, error) {
	conn, err := s.hub.DialSandbox(ctx, id)
	if err != nil {
		return -1, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { abandon(conn) })
	defer stop()
	return agentproto.RunExec(conn, ex, agentproto.ExecIO{Stdout: out, Stderr: out})
}

type tailBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.limit; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(string(t.buf), "")
}
