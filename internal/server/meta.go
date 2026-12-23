package server

import (
	"context"
	"net/http"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type metaKey struct{}

func (s *Server) meta(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		node, ok := s.workerNode(w, r)
		if !ok {
			return
		}
		rec, err := s.store.Sandbox(r.Context(), r.Header.Get(api.HeaderSandbox))
		if err != nil || rec.NodeID != node.ID {
			writeError(w, http.StatusNotFound, "unknown sandbox")
			return
		}
		if err := s.refuseSuspended(r.Context(), rec.UserID); err != nil {
			writeFailure(w, err)
			return
		}
		if rec.Clean && !cleanMetaRoutes[r.Pattern] {
			writeError(w, http.StatusForbidden, cleanRefusal)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), metaKey{}, rec)))
	}
}

const cleanRefusal = "this is a clean sandbox: it gets none of its owner's credentials, logins, secrets or apps"

var cleanMetaRoutes = map[string]bool{
	"GET /api/v1/meta/self":                  true,
	"POST /api/v1/meta/ports":                true,
	"DELETE /api/v1/meta/ports/{port}":       true,
	"POST /api/v1/meta/files":                true,
	"POST /api/v1/meta/hooks":                true,
	"POST /api/v1/meta/routines/schedule":    true,
	"POST /api/v1/meta/routines/suggest":     true,
	"GET /api/v1/meta/routines":              true,
	"POST /api/v1/meta/routines/{id}/cancel": true,
	"POST /api/v1/meta/runs/report":          true,
}

func metaSandbox(r *http.Request) store.SandboxRecord {
	return r.Context().Value(metaKey{}).(store.SandboxRecord)
}

func (s *Server) handleMetaGitHubToken(w http.ResponseWriter, r *http.Request) {
	owner, err := s.store.User(r.Context(), metaSandbox(r).UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "this sandbox has no owner")
		return
	}
	token, exp, account, err := s.githubToken(r.Context(), owner, r.URL.Query().Get("owner"), r.URL.Query().Get("repo"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expiresAt": exp, "account": account})
}

func (s *Server) handleMetaGitHubUserToken(w http.ResponseWriter, r *http.Request) {
	owner, err := s.store.User(r.Context(), metaSandbox(r).UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "this sandbox has no owner")
		return
	}
	if t, err := s.currentGitHubUserToken(r.Context(), owner.ID); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"token": t.Token, "expiresAt": t.ExpiresAt, "account": owner.Login})
		return
	}
	s.handleMetaGitHubToken(w, r)
}

func (s *Server) handleMetaSelf(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sandboxView(metaSandbox(r)))
}

func (s *Server) handleMetaHostPort(w http.ResponseWriter, r *http.Request) {
	s.serveHostPort(w, r, metaSandbox(r))
}

func (s *Server) handleMetaUnhostPort(w http.ResponseWriter, r *http.Request) {
	s.serveUnhostPort(w, r, metaSandbox(r))
}
