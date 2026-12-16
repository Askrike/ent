package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func (s *Server) databaseSettings() api.Database {
	info := s.store.Database()
	return api.Database{Engine: string(info.Dialect), Location: info.Location, FromEnv: info.FromEnv}
}

func (s *Server) handleGetDatabase(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.databaseSettings())
}

func (s *Server) handleSetDatabase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Engine string `json:"engine"`
		URL    string `json:"url"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	url := strings.TrimSpace(req.URL)
	switch req.Engine {
	case string(store.SQLite):
		url = ""
	case string(store.Postgres):
		if err := store.ValidPostgresURL(url); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "engine must be sqlite or postgres")
		return
	}
	s.log.Info("database: copying everything to a new database and switching to it", "engine", req.Engine)
	report, err := s.store.SwitchDatabase(r.Context(), url)
	switch {
	case errors.Is(err, store.ErrDatabaseFromEnv), errors.Is(err, store.ErrDatabaseNotEmpty):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		s.log.Warn("database: switch failed, still on the old database", "err", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	out := s.databaseSettings()
	out.Copied = report.Rows
	s.log.Info("database: switched", "engine", out.Engine, "location", out.Location, "rows", report.Rows)
	auditDetail(r, "engine", out.Engine)
	auditDetail(r, "location", out.Location)
	auditDetail(r, "rows", report.Rows)
	writeJSON(w, http.StatusOK, out)
}
