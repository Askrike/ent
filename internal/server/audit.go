package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type auditedRoute struct {
	action string
	target string
}

var auditedAdminRoutes = map[string]auditedRoute{
	"POST /api/v1/users":                                                {"user.add", "user"},
	"PATCH /api/v1/users/{id}":                                          {"user.quota", "user"},
	"DELETE /api/v1/users/{id}":                                         {"user.delete", "user"},
	"PATCH /api/v1/admin/users/{id}":                                    {"user.quota", "user"},
	"DELETE /api/v1/admin/users/{id}":                                   {"user.delete", "user"},
	"POST /api/v1/admin/users/{id}/admin":                               {"user.admin", "user"},
	"POST /api/v1/admin/users/{id}/suspend":                             {"user.suspend", "user"},
	"POST /api/v1/admin/users/{id}/unsuspend":                           {"user.unsuspend", "user"},
	"POST /api/v1/admin/pages/{ext}/{page}/actions/{action}":            {"extension.action", ""},
	"POST /api/v1/admin/users/{id}/pages/{ext}/{page}/actions/{action}": {"extension.action", "user"},
	"POST /api/v1/admin/flags/{id}/dismiss":                             {"flag.dismiss", "flag"},
	"PUT /api/v1/admin/signup":                                          {"settings.signup", "signup"},
	"PUT /api/v1/admin/database":                                        {"settings.database", "database"},
	"POST /api/v1/admin/database/check":                                 {"settings.database_check", "database"},
	"POST /api/v1/admin/update/install":                                 {"server.update", ""},
	"POST /api/v1/admin/workers/{id}/update":                            {"worker.upgrade", "worker"},
	"PATCH /api/v1/nodes/{id}":                                          {"worker.update", "worker"},
	"DELETE /api/v1/nodes/{id}":                                         {"worker.delete", "worker"},
	"POST /api/v1/nodes/{id}/image/rebuild":                             {"worker.rebuild_image", "worker"},
	"POST /api/v1/join-tokens":                                          {"worker.join_token_create", "join_token"},
	"DELETE /api/v1/join-tokens/{id}":                                   {"worker.join_token_delete", "join_token"},
	"POST /api/v1/admin/apps":                                           {"settings.app_add", "app"},
	"PUT /api/v1/admin/apps/{app}":                                      {"settings.app_update", "app"},
	"DELETE /api/v1/admin/apps/{app}":                                   {"settings.app_delete", "app"},
	"POST /api/v1/admin/slack/app":                                      {"settings.slack_app_set", "slack"},
	"DELETE /api/v1/admin/slack/app":                                    {"settings.slack_app_delete", "slack"},
	"POST /api/v1/admin/slack/installations":                            {"settings.slack_install_add", "slack"},
	"DELETE /api/v1/admin/slack/installations/{team}":                   {"settings.slack_install_delete", "slack"},
	"POST /api/v1/integrations/github/manifest":                         {"settings.github_app_create", "github"},
	"DELETE /api/v1/integrations/github":                                {"settings.github_app_delete", "github"},
}

type auditNote struct {
	kind    string
	id      string
	label   string
	details map[string]any
	skip    bool
}

type auditKey struct{}

func noteFrom(r *http.Request) *auditNote {
	n, _ := r.Context().Value(auditKey{}).(*auditNote)
	return n
}

func auditTarget(r *http.Request, kind, id, label string) {
	if n := noteFrom(r); n != nil {
		n.kind, n.id, n.label = kind, id, label
	}
}

func auditDetail(r *http.Request, key string, value any) {
	if n := noteFrom(r); n != nil {
		if n.details == nil {
			n.details = map[string]any{}
		}
		n.details[key] = value
	}
}

func auditSkip(r *http.Request) {
	if n := noteFrom(r); n != nil {
		n.skip = true
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *Server) audited(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		route, ok := auditedAdminRoutes[r.Pattern]
		if !ok || r.Method == http.MethodGet {
			next(w, r)
			return
		}
		note := &auditNote{kind: route.target}
		for _, name := range []string{"id", "app", "team"} {
			if v := r.PathValue(name); v != "" {
				note.id = v
				break
			}
		}
		rec := &statusRecorder{ResponseWriter: w}
		next(rec, r.WithContext(context.WithValue(r.Context(), auditKey{}, note)))
		if note.skip || rec.status >= 400 {
			return
		}
		s.recordAudit(r.Context(), principalFrom(r.Context()).user, route.action, note)
	}
}

func (s *Server) recordAudit(ctx context.Context, actor api.User, action string, note *auditNote) {
	entry := api.AuditEntry{
		At:          time.Now().UTC(),
		ActorID:     actor.ID,
		ActorLogin:  actor.Login,
		Action:      action,
		TargetKind:  note.kind,
		TargetID:    note.id,
		TargetLabel: note.label,
		Details:     note.details,
	}
	if err := s.store.RecordAudit(context.WithoutCancel(ctx), entry); err != nil {
		s.log.Warn("recording an audit entry failed", "action", action, "err", err)
	}
}

func (s *Server) auditForeignSandbox(r *http.Request, rec store.SandboxRecord, action string, details map[string]any) {
	p := principalFrom(r.Context())
	if !p.admin() || rec.UserID == p.user.ID {
		return
	}
	if details == nil {
		details = map[string]any{}
	}
	details["owner"] = rec.Owner
	s.recordAudit(r.Context(), p.user, action, &auditNote{kind: "sandbox", id: rec.ID, label: rec.Name, details: details})
}

func auditQuery(r *http.Request) (store.AuditQuery, error) {
	q := r.URL.Query()
	out := store.AuditQuery{Actor: q.Get("actor"), Action: q.Get("action"), Target: q.Get("target")}
	if raw := q.Get("before"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return out, failWith(http.StatusBadRequest, "before must be an audit entry ID")
		}
		out.Before = n
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return out, failWith(http.StatusBadRequest, "limit must be a positive number")
		}
		out.Limit = n
	}
	var err error
	if out.Since, err = queryTime(q.Get("since")); err != nil {
		return out, err
	}
	if out.Until, err = queryTime(q.Get("until")); err != nil {
		return out, err
	}
	return out, nil
}

func queryTime(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return &t, nil
		}
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		t := time.Now().Add(-d)
		return &t, nil
	}
	if strings.HasSuffix(raw, "d") {
		if n, err := strconv.Atoi(strings.TrimSuffix(raw, "d")); err == nil && n > 0 {
			t := time.Now().Add(-time.Duration(n) * 24 * time.Hour)
			return &t, nil
		}
	}
	return nil, failWith(http.StatusBadRequest, "times look like 2026-12-01, an RFC 3339 time, or a duration back from now like 24h or 7d")
}

func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	q, err := auditQuery(r)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	entries, err := s.store.Audit(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	actions, err := s.store.AuditActions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	page := api.AuditPage{Entries: entries, Actions: actions}
	if len(entries) == q.Limit {
		page.Next = entries[len(entries)-1].ID
	}
	writeJSON(w, http.StatusOK, page)
}
