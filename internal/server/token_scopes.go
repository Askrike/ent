package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/Askrike/ent/internal/api"
)

var readOnlyRoutes = map[string]bool{
	"/mcp":                                                   true,
	"GET /api/v1/me":                                         true,
	"GET /api/v1/sizes":                                      true,
	"GET /api/v1/nodes":                                      true,
	"GET /api/v1/sandboxes":                                  true,
	"GET /api/v1/sessions":                                   true,
	"GET /api/v1/sandboxes/{id}":                             true,
	"GET /api/v1/sandboxes/{id}/stats":                       true,
	"GET /api/v1/sandboxes/{id}/listening":                   true,
	"GET /api/v1/sandboxes/{id}/sessions":                    true,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/events":       true,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/messages":     true,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/prompt":       true,
	"GET /api/v1/sandboxes/{id}/sessions/{sid}/images/{ref}": true,
	"GET /api/v1/templates":                                  true,
	"GET /api/v1/templates/{id}":                             true,
	"GET /api/v1/routines":                                   true,
	"GET /api/v1/routines/health":                            true,
	"GET /api/v1/routines/{id}":                              true,
	"GET /api/v1/routines/{id}/runs":                         true,
	"GET /api/v1/runs/{id}":                                  true,
}

const maxTokenSandboxes = 100

func (s *Server) tokenScope(ctx context.Context, p principal, req api.CreateAPITokenRequest) (api.APIToken, error) {
	scope := api.APIToken{ReadOnly: req.ReadOnly, Limited: req.Limited || len(req.Sandboxes) > 0}
	if len(req.Sandboxes) > maxTokenSandboxes {
		return scope, failWith(http.StatusBadRequest, fmt.Sprintf("a token can be limited to at most %d sandboxes", maxTokenSandboxes))
	}
	if scope.ReadOnly && scope.Limited && len(req.Sandboxes) == 0 {
		return scope, failWith(http.StatusBadRequest, "a read-only token can't create sandboxes, so limiting it to the ones it creates would leave it nothing to read: name the sandboxes it may read")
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

func creatorToken(p principal) string {
	if p.limited {
		return p.tokenID
	}
	return ""
}
