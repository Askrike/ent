package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type sandboxRight int

const (
	rightNone sandboxRight = iota
	rightView
	rightUse
	rightOwn
)

func rightOf(role api.SandboxRole) sandboxRight {
	switch role {
	case api.RoleView:
		return rightView
	case api.RoleUse:
		return rightUse
	}
	return rightNone
}

const maxSandboxMembers = 50

const sharedPreviewLinkTTL = time.Hour

type memberKey struct {
	sandboxID string
	userID    string
}

type memberGrant struct {
	need    sandboxRight
	have    sandboxRight
	cancel  context.CancelFunc
	release func()
}

type memberGrantKey struct{}

func grantFrom(ctx context.Context) *memberGrant {
	g, _ := ctx.Value(memberGrantKey{}).(*memberGrant)
	return g
}

func memberRight(ctx context.Context) sandboxRight {
	if g := grantFrom(ctx); g != nil {
		return g.have
	}
	return rightNone
}

func (s *Server) sharedWith(need sandboxRight, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		g := &memberGrant{need: need, cancel: cancel}
		defer func() {
			if g.release != nil {
				g.release()
			}
		}()
		next(w, r.WithContext(context.WithValue(ctx, memberGrantKey{}, g)))
	}
}

type memberStreams struct {
	mu    sync.Mutex
	next  int
	conns map[memberKey]map[int]context.CancelFunc
}

func (m *memberStreams) add(key memberKey, cancel context.CancelFunc) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conns == nil {
		m.conns = map[memberKey]map[int]context.CancelFunc{}
	}
	if m.conns[key] == nil {
		m.conns[key] = map[int]context.CancelFunc{}
	}
	m.next++
	id := m.next
	m.conns[key][id] = cancel
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.conns[key], id)
		if len(m.conns[key]) == 0 {
			delete(m.conns, key)
		}
	}
}

func (m *memberStreams) cut(key memberKey) {
	m.mu.Lock()
	cancels := m.conns[key]
	delete(m.conns, key)
	m.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (s *Server) memberRightOn(ctx context.Context, p principal, rec store.SandboxRecord) sandboxRight {
	if p.user.ID == "" || p.scoped() || rec.UserID == "" || rec.UserID == p.user.ID || rec.TemplateCopy() {
		return rightNone
	}
	role, err := s.store.SandboxMemberRole(ctx, rec.ID, p.user.ID)
	if err != nil {
		return rightNone
	}
	owner, err := s.store.User(ctx, rec.UserID)
	if err != nil || owner.Suspended() {
		return rightNone
	}
	return rightOf(api.SandboxRole(role))
}

func (s *Server) admitMember(w http.ResponseWriter, r *http.Request, rec store.SandboxRecord) bool {
	have := s.memberRightOn(r.Context(), principalFrom(r.Context()), rec)
	if have == rightNone {
		writeError(w, http.StatusNotFound, "sandbox not found")
		return false
	}
	g := grantFrom(r.Context())
	if g == nil {
		writeError(w, http.StatusForbidden, "only the owner of this sandbox can do this")
		return false
	}
	if have < g.need {
		writeError(w, http.StatusForbidden, "you can only watch this sandbox: ask its owner for use access")
		return false
	}
	g.have = have
	if g.release == nil {
		g.release = s.memberStreams.add(memberKey{sandboxID: rec.ID, userID: principalFrom(r.Context()).user.ID}, g.cancel)
	}
	return true
}

func (s *Server) sharedSandboxes(ctx context.Context, p principal) ([]store.SandboxRecord, map[string]sandboxRight, error) {
	if p.user.ID == "" || p.scoped() {
		return nil, nil, nil
	}
	roles, err := s.store.SandboxRolesOf(ctx, p.user.ID)
	if err != nil || len(roles) == 0 {
		return nil, nil, err
	}
	var out []store.SandboxRecord
	rights := map[string]sandboxRight{}
	for id := range roles {
		rec, err := s.store.Sandbox(ctx, id)
		if err != nil {
			continue
		}
		if right := s.memberRightOn(ctx, p, rec); right != rightNone {
			out = append(out, rec)
			rights[rec.ID] = right
		}
	}
	return out, rights, nil
}

func roleName(right sandboxRight) api.SandboxRole {
	switch right {
	case rightView:
		return api.RoleView
	case rightUse:
		return api.RoleUse
	}
	return ""
}

func (s *Server) sandboxViewAs(rec store.SandboxRecord, right sandboxRight) api.Sandbox {
	sb := s.sandboxView(rec)
	sb.Access = roleName(right)
	return sb
}

func memberView(m store.SandboxMember) api.SandboxMember {
	return api.SandboxMember{UserID: m.UserID, Login: m.Login, Name: m.Name, AvatarURL: m.AvatarURL, Role: api.SandboxRole(m.Role), CreatedAt: m.CreatedAt}
}

func (s *Server) membersView(ctx context.Context, sandboxID string) ([]api.SandboxMember, error) {
	members, err := s.store.SandboxMembers(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	out := make([]api.SandboxMember, 0, len(members))
	for _, m := range members {
		out = append(out, memberView(m))
	}
	return out, nil
}

func (s *Server) handleListSandboxMembers(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	members, err := s.membersView(r.Context(), rec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, members)
}

func (s *Server) handleShareSandbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	var req api.ShareSandboxRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Role.Valid() {
		writeError(w, http.StatusBadRequest, "role must be view or use")
		return
	}
	login := strings.TrimPrefix(strings.TrimSpace(req.Login), "@")
	if login == "" {
		writeError(w, http.StatusBadRequest, "name the person to share with by their GitHub login")
		return
	}
	ctx := r.Context()
	user, err := s.store.UserByLogin(ctx, login)
	byAdmin := principalFrom(ctx).admin()
	if errors.Is(err, store.ErrNotFound) || (err == nil && user.Suspended() && !byAdmin) {
		if byAdmin {
			writeError(w, http.StatusNotFound, "nobody named "+login+" uses this ent server: add them in Admin → Users first")
			return
		}
		writeError(w, http.StatusNotFound, "nobody named "+login+" has an account here yet: check the spelling of their GitHub login, or share once they have signed in")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if user.ID == rec.UserID {
		writeError(w, http.StatusBadRequest, "this sandbox already belongs to "+login)
		return
	}
	if user.Suspended() {
		writeError(w, http.StatusConflict, login+" is suspended on this server")
		return
	}
	existing, err := s.store.SandboxMembers(ctx, rec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	previous := ""
	for _, m := range existing {
		if m.UserID == user.ID {
			previous = m.Role
		}
	}
	if previous == "" && len(existing) >= maxSandboxMembers {
		writeError(w, http.StatusConflict, "a sandbox can be shared with at most 50 people")
		return
	}
	p := principalFrom(ctx)
	if err := s.store.PutSandboxMember(ctx, store.SandboxMember{SandboxID: rec.ID, UserID: user.ID, Role: string(req.Role), AddedBy: p.user.ID, CreatedAt: time.Now().UTC()}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rightOf(req.Role) < rightOf(api.SandboxRole(previous)) {
		s.memberStreams.cut(memberKey{sandboxID: rec.ID, userID: user.ID})
		go s.stopGuestClaudeSessions(rec.ID, user.ID)
	}
	s.auditForeignSandbox(r, rec, "sandbox.share", map[string]any{"with": user.Login, "role": string(req.Role)})
	s.publishSandbox(rec.ID)
	members, err := s.membersView(ctx, rec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, members)
}

func (s *Server) handleUnshareSandbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	userID := r.PathValue("user")
	if u, err := s.store.UserByLogin(ctx, strings.TrimPrefix(userID, "@")); err == nil {
		if _, err := s.store.SandboxMemberRole(ctx, rec.ID, userID); errors.Is(err, store.ErrNotFound) {
			userID = u.ID
		}
	}
	removed, err := s.store.DeleteSandboxMember(ctx, rec.ID, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "this sandbox is not shared with them")
		return
	}
	s.memberStreams.cut(memberKey{sandboxID: rec.ID, userID: userID})
	go s.stopGuestClaudeSessions(rec.ID, userID)
	who := userID
	if u, err := s.store.User(ctx, userID); err == nil {
		who = u.Login
	}
	s.auditForeignSandbox(r, rec, "sandbox.unshare", map[string]any{"with": who})
	s.publishSandbox(rec.ID)
	s.events.Publish(api.Event{Type: api.EventSandboxRevoked, Deleted: rec.ID, UserID: userID})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLeaveSandbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := principalFrom(ctx)
	rec, err := s.store.Sandbox(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "sandbox not found")
		return
	}
	removed, err := s.store.DeleteSandboxMember(ctx, rec.ID, p.user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "sandbox not found")
		return
	}
	s.memberStreams.cut(memberKey{sandboxID: rec.ID, userID: p.user.ID})
	go s.stopGuestClaudeSessions(rec.ID, p.user.ID)
	s.publishSandbox(rec.ID)
	s.events.Publish(api.Event{Type: api.EventSandboxRevoked, Deleted: rec.ID, UserID: p.user.ID})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteSandboxRecord(ctx context.Context, id string) {
	members, _ := s.store.SandboxMembers(ctx, id)
	s.store.DeleteSandbox(ctx, id)
	s.publishSandbox(id)
	for _, m := range members {
		s.memberStreams.cut(memberKey{sandboxID: id, userID: m.UserID})
		s.events.Publish(api.Event{Type: "sandbox.deleted", Deleted: id, UserID: m.UserID})
	}
}

func (s *Server) sharedEventFor(ctx context.Context, p principal, e api.Event) (api.Event, bool) {
	if p.admin() || p.scoped() {
		return e, false
	}
	var sandboxID string
	switch e.Type {
	case "sandbox":
		if e.Sandbox == nil || e.Sandbox.UserID == p.user.ID {
			return e, false
		}
		sandboxID = e.Sandbox.ID
	case "sessions", "session.deleted":
		if e.UserID == p.user.ID {
			return e, false
		}
		sandboxID = e.SandboxID
	case "message":
		if e.Message == nil || e.UserID == p.user.ID {
			return e, false
		}
		sandboxID = e.Message.SandboxID
	default:
		return e, false
	}
	rec, err := s.store.Sandbox(ctx, sandboxID)
	if err != nil {
		return e, false
	}
	right := s.memberRightOn(ctx, p, rec)
	if right == rightNone {
		return e, false
	}
	if e.Sandbox != nil {
		sb := *e.Sandbox
		sb.Access = roleName(right)
		e.Sandbox = &sb
	}
	return e, true
}
