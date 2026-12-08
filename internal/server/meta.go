package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

type metaKey struct{}

func (s *Server) meta(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		node, err := s.store.NodeByTokenHash(r.Context(), hashToken(token))
		if err != nil || token == "" {
			writeError(w, http.StatusUnauthorized, "unknown worker")
			return
		}
		rec, err := s.store.Sandbox(r.Context(), r.Header.Get(api.HeaderSandbox))
		if err != nil || rec.NodeID != node.ID {
			writeError(w, http.StatusNotFound, "unknown sandbox")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), metaKey{}, rec)))
	}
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
	token, exp, account, err := s.githubToken(r.Context(), owner, r.URL.Query().Get("owner"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expiresAt": exp, "account": account})
}

func (s *Server) handleMetaSelf(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sandboxView(metaSandbox(r)))
}

func (s *Server) handleMetaHostPort(w http.ResponseWriter, r *http.Request) {
	var req api.HostPortRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	port, err := s.hostPort(r.Context(), metaSandbox(r), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, port)
}
