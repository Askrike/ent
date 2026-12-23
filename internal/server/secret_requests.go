package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	secretRequestsSetting = "secrets.requests"
	secretRequestTTL      = 24 * time.Hour
	secretRequestWait     = 15 * time.Second
	secretRequestPush     = 45 * time.Second
	secretConfigureWait   = 20 * time.Second
	maxSecretValueBytes   = 64 << 10
)

type secretRequestEntry struct {
	req     api.SecretRequest
	userID  string
	saving  bool
	changed chan struct{}
}

type secretRequests struct {
	mu     sync.Mutex
	byID   map[string]*secretRequestEntry
	loaded bool
}

type storedSecretRequest struct {
	Request api.SecretRequest `json:"request"`
	UserID  string            `json:"userId"`
}

func (s *Server) secretRequestsLocked() {
	if s.secrets.byID == nil {
		s.secrets.byID = map[string]*secretRequestEntry{}
	}
	if s.secrets.loaded {
		return
	}
	s.secrets.loaded = true
	saved := map[string]storedSecretRequest{}
	s.loadPending(context.Background(), secretRequestsSetting, &saved)
	for id, v := range saved {
		if _, ok := s.secrets.byID[id]; !ok && time.Since(v.Request.CreatedAt) < secretRequestTTL {
			s.secrets.byID[id] = &secretRequestEntry{req: v.Request, userID: v.UserID, changed: make(chan struct{})}
		}
	}
}

func (s *Server) publishSecretRequestLocked(e *secretRequestEntry) {
	out := map[string]storedSecretRequest{}
	for id, other := range s.secrets.byID {
		out[id] = storedSecretRequest{Request: other.req, UserID: other.userID}
	}
	s.savePending(context.Background(), secretRequestsSetting, out, len(out) == 0)
	sb := api.Sandbox{ID: e.req.SandboxID, Name: e.req.SandboxName, UserID: e.userID}
	req := e.req
	s.events.Publish(api.Event{Type: api.EventSecretRequest, Sandbox: &sb, UserID: e.userID, SecretRequest: &req})
	close(e.changed)
	e.changed = make(chan struct{})
	if req.ClaudeID != "" {
		go s.publishSessions(req.SandboxID)
	}
}

func validSecretName(name string) error {
	if !envKeyRe.MatchString(name) {
		return fmt.Errorf("%q is not a valid environment variable name: use letters, digits and _, not starting with a digit", name)
	}
	if sandboxOwnedEnv(name) {
		return fmt.Errorf("%s is set by the sandbox itself and cannot be overridden; pick another name", name)
	}
	return nil
}

func (s *Server) createSecretRequest(rec store.SandboxRecord, in api.SecretRequestCreate) (api.SecretRequest, error) {
	name := strings.TrimSpace(in.Name)
	if err := validSecretName(name); err != nil {
		return api.SecretRequest{}, failWith(http.StatusBadRequest, err.Error())
	}
	now := time.Now().UTC()
	s.secrets.mu.Lock()
	defer s.secrets.mu.Unlock()
	s.secretRequestsLocked()
	for id, e := range s.secrets.byID {
		if now.Sub(e.req.CreatedAt) > secretRequestTTL {
			delete(s.secrets.byID, id)
		}
	}
	for _, e := range s.secrets.byID {
		if e.req.SandboxID == rec.ID && e.req.ClaudeID == in.ClaudeID && e.req.Name == name && e.req.State == api.SecretRequestAsking {
			e.req.Reason = strings.TrimSpace(in.Reason)
			e.req.ToolUseID = in.ToolUseID
			e.req.UpdatedAt = now
			s.publishSecretRequestLocked(e)
			return e.req, nil
		}
	}
	e := &secretRequestEntry{
		userID:  rec.UserID,
		changed: make(chan struct{}),
		req: api.SecretRequest{
			ID:          "sr_" + randomID(10),
			SandboxID:   rec.ID,
			SandboxName: rec.Name,
			ClaudeID:    in.ClaudeID,
			ToolUseID:   in.ToolUseID,
			Name:        name,
			Reason:      strings.TrimSpace(in.Reason),
			State:       api.SecretRequestAsking,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
	s.secrets.byID[e.req.ID] = e
	s.publishSecretRequestLocked(e)
	return e.req, nil
}

func (s *Server) secretRequestPage(req api.SecretRequest) string {
	page := s.cfg.BaseURL + "/sandboxes/" + url.PathEscape(req.SandboxName)
	if req.ClaudeID != "" {
		return page + "/sessions/" + url.PathEscape(req.ClaudeID)
	}
	return page
}

func (s *Server) notifySecretRequest(ctx context.Context, req api.SecretRequest) {
	time.Sleep(secretRequestPush)
	if current, ok := s.secretRequest(req.ID); !ok || current.State != api.SecretRequestAsking {
		return
	}
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil {
		return
	}
	s.secrets.mu.Lock()
	e, ok := s.secrets.byID[req.ID]
	userID := ""
	if ok {
		userID = e.userID
	}
	s.secrets.mu.Unlock()
	if userID == "" {
		return
	}
	msg := pushMessage{Title: "Paste " + req.Name, Body: pushBody("needs "+req.Name, req.SandboxName, req.Reason), URL: s.secretRequestPage(req), Tag: req.ID}
	for _, sub := range subs {
		if sub.UserID != userID {
			continue
		}
		if err := s.deliver(ctx, sub, msg); err != nil {
			s.log.Warn("secret request push failed", "sandbox", req.SandboxName, "err", err)
		}
	}
}

func (s *Server) secretRequest(id string) (api.SecretRequest, bool) {
	s.secrets.mu.Lock()
	defer s.secrets.mu.Unlock()
	s.secretRequestsLocked()
	e, ok := s.secrets.byID[id]
	if !ok {
		return api.SecretRequest{}, false
	}
	return e.req, true
}

func (s *Server) ownedSecretRequest(id, userID string) (*secretRequestEntry, bool) {
	s.secretRequestsLocked()
	e, ok := s.secrets.byID[id]
	if !ok || e.userID != userID {
		return nil, false
	}
	return e, true
}

func (s *Server) settleSecretRequest(id string, change func(*api.SecretRequest)) {
	s.secrets.mu.Lock()
	defer s.secrets.mu.Unlock()
	s.secretRequestsLocked()
	e, ok := s.secrets.byID[id]
	if !ok {
		return
	}
	change(&e.req)
	e.req.UpdatedAt = time.Now().UTC()
	s.publishSecretRequestLocked(e)
}

func (s *Server) endSecretRequests(sandboxID string) {
	s.secrets.mu.Lock()
	defer s.secrets.mu.Unlock()
	s.secretRequestsLocked()
	for _, e := range s.secrets.byID {
		if e.req.SandboxID != sandboxID || e.req.Settled() || e.saving {
			continue
		}
		e.req.State = api.SecretRequestEnded
		e.req.Detail = "the sandbox stopped before you answered"
		e.req.UpdatedAt = time.Now().UTC()
		s.publishSecretRequestLocked(e)
	}
}

func (s *Server) askingSecrets() map[string]string {
	s.secrets.mu.Lock()
	defer s.secrets.mu.Unlock()
	s.secretRequestsLocked()
	names := map[string]string{}
	for _, e := range s.secrets.byID {
		if e.req.ClaudeID != "" && e.req.State == api.SecretRequestAsking {
			names[e.req.ClaudeID] = e.req.Name
		}
	}
	return names
}

func (s *Server) waitSecretRequest(ctx context.Context, id, sandboxID, since string) (api.SecretRequest, error) {
	deadline := time.NewTimer(secretRequestWait)
	defer deadline.Stop()
	for {
		s.secrets.mu.Lock()
		s.secretRequestsLocked()
		e, ok := s.secrets.byID[id]
		if !ok || e.req.SandboxID != sandboxID {
			s.secrets.mu.Unlock()
			return api.SecretRequest{}, failWith(http.StatusNotFound, "secret request not found")
		}
		out := e.req
		changed := e.changed
		s.secrets.mu.Unlock()
		if out.State != since {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-deadline.C:
			return out, nil
		case <-changed:
		}
	}
}

func (s *Server) answerSecretRequest(ctx context.Context, id, userID string, in api.SecretAnswer) (api.SecretRequest, error) {
	name := strings.TrimSpace(in.Name)
	value := strings.TrimSpace(in.Value)
	if err := validSecretName(name); err != nil {
		return api.SecretRequest{}, failWith(http.StatusBadRequest, err.Error())
	}
	if value == "" {
		return api.SecretRequest{}, failWith(http.StatusBadRequest, "paste a value first")
	}
	if len(value) > maxSecretValueBytes {
		return api.SecretRequest{}, failWith(http.StatusBadRequest, "that value is too long for an environment variable")
	}
	s.secrets.mu.Lock()
	e, ok := s.ownedSecretRequest(id, userID)
	if !ok {
		s.secrets.mu.Unlock()
		return api.SecretRequest{}, failWith(http.StatusNotFound, "secret request not found")
	}
	if e.req.Settled() || e.saving {
		req := e.req
		s.secrets.mu.Unlock()
		return req, nil
	}
	e.saving = true
	sandboxID := e.req.SandboxID
	s.secrets.mu.Unlock()

	finish := func(change func(*api.SecretRequest)) api.SecretRequest {
		s.secrets.mu.Lock()
		defer s.secrets.mu.Unlock()
		e.saving = false
		if change != nil {
			change(&e.req)
			e.req.UpdatedAt = time.Now().UTC()
			s.publishSecretRequestLocked(e)
		}
		return e.req
	}
	if err := s.store.SetEnvVar(ctx, userID, name, value, true); err != nil {
		finish(nil)
		return api.SecretRequest{}, err
	}
	s.settingsChanged(userID)
	rec, recErr := s.store.Sandbox(ctx, sandboxID)
	detail := ""
	if recErr != nil || rec.State != api.SandboxRunning {
		detail = "The sandbox gets it when it starts again."
	} else {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), secretConfigureWait)
		err := s.configure(cctx, rec)
		cancel()
		if err != nil {
			s.log.Warn("configure after secret answer failed", "sandbox", rec.Name, "err", err)
			detail = "ent could not refresh the sandbox right away; it gets the value within a minute or on its next start."
		}
	}
	go s.reconfigureOthers(userID, sandboxID)
	_, shadowed := rec.Env[name]
	return finish(func(r *api.SecretRequest) {
		r.State = api.SecretRequestSaved
		r.SavedName = name
		r.Shadowed = shadowed
		r.Detail = detail
	}), nil
}

func (s *Server) reconfigureOthers(userID, except string) {
	recs, err := s.store.ListUserSandboxes(context.Background(), userID)
	if err != nil {
		return
	}
	others := recs[:0]
	for _, rec := range recs {
		if rec.ID != except {
			others = append(others, rec)
		}
	}
	s.reconfigureRunning(others)
}

func (s *Server) handleMetaCreateSecretRequest(w http.ResponseWriter, r *http.Request) {
	var in api.SecretRequestCreate
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req, err := s.createSecretRequest(metaSandbox(r), in)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if req.CreatedAt.Equal(req.UpdatedAt) {
		go s.notifySecretRequest(context.WithoutCancel(r.Context()), req)
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleMetaWaitSecretRequest(w http.ResponseWriter, r *http.Request) {
	out, err := s.waitSecretRequest(r.Context(), r.PathValue("rid"), metaSandbox(r).ID, r.URL.Query().Get("since"))
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMetaEndSecretRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Detail string `json:"detail"`
	}
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("rid")
	sandboxID := metaSandbox(r).ID
	s.secrets.mu.Lock()
	s.secretRequestsLocked()
	e, ok := s.secrets.byID[id]
	if !ok || e.req.SandboxID != sandboxID {
		s.secrets.mu.Unlock()
		writeError(w, http.StatusNotFound, "secret request not found")
		return
	}
	if !e.req.Settled() && !e.saving {
		e.req.State = api.SecretRequestEnded
		e.req.Detail = strings.TrimSpace(in.Detail)
		e.req.UpdatedAt = time.Now().UTC()
		s.publishSecretRequestLocked(e)
	}
	out := e.req
	s.secrets.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListSecretRequests(w http.ResponseWriter, r *http.Request) {
	userID := currentUserID(r)
	s.secrets.mu.Lock()
	s.secretRequestsLocked()
	out := []api.SecretRequest{}
	for _, e := range s.secrets.byID {
		if e.userID == userID {
			out = append(out, e.req)
		}
	}
	s.secrets.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAnswerSecretRequest(w http.ResponseWriter, r *http.Request) {
	var in api.SecretAnswer
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.answerSecretRequest(r.Context(), r.PathValue("rid"), currentUserID(r), in)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeclineSecretRequest(w http.ResponseWriter, r *http.Request) {
	s.secrets.mu.Lock()
	e, ok := s.ownedSecretRequest(r.PathValue("rid"), currentUserID(r))
	if !ok {
		s.secrets.mu.Unlock()
		writeError(w, http.StatusNotFound, "secret request not found")
		return
	}
	if !e.req.Settled() && !e.saving {
		e.req.State = api.SecretRequestDeclined
		e.req.UpdatedAt = time.Now().UTC()
		s.publishSecretRequestLocked(e)
	}
	out := e.req
	s.secrets.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}
