package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

var routePermissions = map[string]string{
	"GET /api/v1/me":                                                   api.PermSandboxesRead,
	"GET /api/v1/sizes":                                                api.PermSandboxesRead,
	"GET /api/v1/nodes":                                                api.PermSandboxesRead,
	"GET /api/v1/sandboxes":                                            api.PermSandboxesRead,
	"GET /api/v1/sandboxes/{id}":                                       api.PermSandboxesRead,
	"GET /api/v1/sandboxes/{id}/stats":                                 api.PermSandboxesRead,
	"GET /api/v1/sandboxes/{id}/listening":                             api.PermSandboxesRead,
	"POST /api/v1/sandboxes":                                           api.PermSandboxesWrite,
	"POST /api/v1/sandboxes/restore":                                   api.PermSandboxesWrite,
	"DELETE /api/v1/sandboxes/{id}":                                    api.PermSandboxesWrite,
	"PATCH /api/v1/sandboxes/{id}":                                     api.PermSandboxesWrite,
	"POST /api/v1/sandboxes/{id}/start":                                api.PermSandboxesWrite,
	"POST /api/v1/sandboxes/{id}/stop":                                 api.PermSandboxesWrite,
	"POST /api/v1/sandboxes/{id}/restart":                              api.PermSandboxesWrite,
	"POST /api/v1/sandboxes/{id}/fork":                                 api.PermSandboxesWrite,
	"POST /api/v1/sandboxes/{id}/move":                                 api.PermSandboxesWrite,
	"POST /api/v1/sandboxes/{id}/provision":                            api.PermSandboxesWrite,
	"POST /api/v1/sandboxes/{id}/exec":                                 api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/terminal":                              api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/terminal/text":                         api.PermSandboxesExec,
	"POST /api/v1/sandboxes/{id}/terminals":                            api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/connect":                               api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/vnc":                                   api.PermSandboxesExec,
	"POST /api/v1/sandboxes/{id}/uploads":                              api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/uploads/{dir}/{name}":                  api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/backup":                                api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/commands":                              api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/folders":                               api.PermSandboxesExec,
	"GET /api/v1/sandboxes/{id}/memories":                              api.PermSandboxesExec,
	"DELETE /api/v1/sandboxes/{id}/memories":                           api.PermSandboxesExec,
	"GET /api/v1/sessions":                                             api.PermSessionsRead,
	"POST /api/v1/sessions/search":                                     api.PermSessionsRead,
	"GET /api/v1/sandboxes/{id}/sessions":                              api.PermSessionsRead,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/events":                 api.PermSessionsRead,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/messages":               api.PermSessionsRead,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/prompt":                 api.PermSessionsRead,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/images/{ref}":           api.PermSessionsRead,
	"POST /api/v1/sandboxes/{id}/sessions":                             api.PermSessionsWrite,
	"DELETE /api/v1/sandboxes/{id}/sessions/{sid}":                     api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/archive":               api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/input":                 api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/interrupt":             api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/engine":                api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/keys":                  api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/messages":              api.PermSessionsWrite,
	"DELETE /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}":      api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/now":          api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}/now":    api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}/resend": api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/model":                 api.PermSessionsWrite,
	"PUT /api/v1/sandboxes/{id}/sessions/{sid}/parent":                 api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/read":                  api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/restore":               api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/resume":                api.PermSessionsWrite,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/share":                  api.PermSessionsWrite,
	"PUT /api/v1/sandboxes/{id}/sessions/{sid}/share":                  api.PermSessionsWrite,
	"DELETE /api/v1/sandboxes/{id}/sessions/{sid}/share":               api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/sessions/{sid}/stop":                  api.PermSessionsWrite,
	"PUT /api/v1/sandboxes/{id}/sessions/{sid}/subagent-model":         api.PermSessionsWrite,
	"POST /api/v1/sandboxes/{id}/ports":                                api.PermPortsWrite,
	"DELETE /api/v1/sandboxes/{id}/ports/{port}":                       api.PermPortsWrite,
	"GET /api/v1/sandboxes/{id}/ports/{port}/open":                     api.PermPortsWrite,
	"POST /api/v1/sandboxes/{id}/ports/{port}/url":                     api.PermPortsWrite,
	"GET /api/v1/templates":                                            api.PermTemplatesRead,
	"GET /api/v1/templates/{id}":                                       api.PermTemplatesRead,
	"POST /api/v1/templates":                                           api.PermTemplatesWrite,
	"DELETE /api/v1/templates/{id}":                                    api.PermTemplatesWrite,
	"GET /api/v1/routines":                                             api.PermRoutinesRead,
	"GET /api/v1/routines/health":                                      api.PermRoutinesRead,
	"GET /api/v1/routines/{id}":                                        api.PermRoutinesRead,
	"GET /api/v1/routines/{id}/runs":                                   api.PermRoutinesRead,
	"GET /api/v1/runs/{id}":                                            api.PermRoutinesRead,
	"POST /api/v1/routines":                                            api.PermRoutinesWrite,
	"PATCH /api/v1/routines/{id}":                                      api.PermRoutinesWrite,
	"DELETE /api/v1/routines/{id}":                                     api.PermRoutinesWrite,
	"POST /api/v1/routines/{id}/run":                                   api.PermRoutinesWrite,
	"POST /api/v1/routines/{id}/triggers/{tid}/rotate":                 api.PermRoutinesWrite,
	"PUT /api/v1/routines/{id}/triggers/{tid}/signing":                 api.PermRoutinesWrite,
	"DELETE /api/v1/routines/{id}/triggers/{tid}/signing":              api.PermRoutinesWrite,
	"POST /api/v1/runs/{id}/cancel":                                    api.PermRoutinesWrite,
	"POST /api/v1/runs/{id}/retry":                                     api.PermRoutinesWrite,
}

const maxTokenSandboxes = 100

func (s *Server) tokenScope(ctx context.Context, p principal, req api.CreateAPITokenRequest) (api.APIToken, error) {
	scope := api.APIToken{Limited: req.Limited || len(req.Sandboxes) > 0}
	requested := slices.Clone(req.Permissions)
	if req.ReadOnly {
		requested = append(requested, api.ReadPermissions()...)
	}
	for _, name := range requested {
		if !api.KnownTokenPermission(name) {
			return scope, failWith(http.StatusBadRequest, fmt.Sprintf("unknown permission %q; choose from %s", name, strings.Join(permissionNames(), ", ")))
		}
	}
	scope.Permissions = api.CanonicalPermissions(requested)
	if scope.Limited {
		if slices.ContainsFunc(req.Permissions, routinePermission) {
			return scope, failWith(http.StatusBadRequest, "a token limited to certain sandboxes can't reach routines, so it can't have routines:read or routines:write: leave them out, or let the token reach all your sandboxes")
		}
		scope.Permissions = slices.DeleteFunc(scope.Permissions, routinePermission)
	}
	if len(req.Sandboxes) > maxTokenSandboxes {
		return scope, failWith(http.StatusBadRequest, fmt.Sprintf("a token can be limited to at most %d sandboxes", maxTokenSandboxes))
	}
	if scope.Limited && len(req.Sandboxes) == 0 && scope.Permissions != nil && !slices.Contains(scope.Permissions, api.PermSandboxesWrite) {
		return scope, failWith(http.StatusBadRequest, "this token can't create sandboxes, so limiting it to the ones it creates would leave it nothing to reach: name its sandboxes or give it sandboxes:write")
	}
	seen := map[string]bool{}
	for _, ref := range req.Sandboxes {
		ref = strings.TrimSpace(ref)
		rec, err := s.store.Sandbox(ctx, ref)
		if err != nil || rec.TemplateCopy() || rec.UserID != p.user.ID {
			return scope, failWith(http.StatusBadRequest, fmt.Sprintf("sandbox %q not found among your own sandboxes", ref))
		}
		if rec.Admin {
			return scope, failWith(http.StatusBadRequest, fmt.Sprintf("%s is an admin sandbox: its own token has full access to your account, so a limited token can't reach it", rec.Name))
		}
		if seen[rec.ID] {
			continue
		}
		seen[rec.ID] = true
		scope.Sandboxes = append(scope.Sandboxes, api.TokenSandbox{ID: rec.ID, Name: rec.Name})
	}
	return scope, nil
}

func routinePermission(name string) bool {
	return name == api.PermRoutinesRead || name == api.PermRoutinesWrite
}

func permissionNames() []string {
	names := make([]string, 0, len(api.TokenPermissions))
	for _, p := range api.TokenPermissions {
		names = append(names, p.Name)
	}
	return names
}

func (p principal) granular() bool {
	return p.permissions != nil
}

func (p principal) restricted() bool {
	return p.scoped() || p.granular()
}

func (p principal) reaches(pattern string) bool {
	if !p.granular() || pattern == "/mcp" {
		return true
	}
	need, ok := routePermissions[pattern]
	return ok && p.permissions[need]
}

func tokenPermissionRefusal(pattern string) string {
	if need, ok := routePermissions[pattern]; ok {
		return fmt.Sprintf("this API token doesn't have the %s permission", need)
	}
	return "this API token has limited permissions, and only a token with full access can do this"
}

func (s *Server) routineInReach(ctx context.Context, p principal, r store.RoutineRecord) bool {
	if !p.restricted() {
		return true
	}
	reachable := func(sandboxID string) bool {
		rec, err := s.store.Sandbox(ctx, sandboxID)
		return err == nil && s.manages(ctx, p, rec)
	}
	if r.SessionID != "" {
		sess, err := s.store.Session(ctx, r.SessionID)
		return err == nil && reachable(sess.SandboxID)
	}
	switch r.Place.Kind {
	case "sandbox", "fork":
		return reachable(r.Place.Sandbox)
	case "template":
		tpl, err := s.store.Template(ctx, r.Place.Template)
		return err == nil && s.templateInReach(ctx, p, tpl)
	}
	return false
}

func creatorToken(p principal) string {
	if p.limited {
		return p.tokenID
	}
	return ""
}
