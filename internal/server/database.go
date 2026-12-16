package server

import (
	"context"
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

func (s *Server) handleCheckDatabase(w http.ResponseWriter, r *http.Request) {
	s.runDatabaseMigration(w, r, s.store.CheckMigration)
}

func (s *Server) handleSetDatabase(w http.ResponseWriter, r *http.Request) {
	s.runDatabaseMigration(w, r, s.store.MigrateDatabase)
}

func (s *Server) runDatabaseMigration(w http.ResponseWriter, r *http.Request, run func(context.Context, string) (store.MigrationReport, error)) {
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
	target := string(store.SQLite)
	if url != "" {
		target = store.RedactDatabaseURL(url)
	}
	auditDetail(r, "to", target)
	report, err := run(r.Context(), url)
	switch {
	case errors.Is(err, store.ErrDatabaseFromEnv), errors.Is(err, store.ErrDatabaseNotEmpty), errors.Is(err, store.ErrDatabaseInUse):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		s.log.Warn("database migration failed; the server still uses its database", "to", target, "err", err)
		writeError(w, http.StatusBadGateway, err.Error()+". Nothing changed: the server still uses its current database.")
		return
	}
	out := s.databaseSettings()
	out.Migration = &api.DatabaseMigration{From: string(report.Source), To: string(report.Target), Tables: report.Tables, Rows: report.Rows, Verified: report.Verified, QueryMS: report.QueryMS, Migrated: report.Migrated}
	auditDetail(r, "rows", report.Rows)
	auditDetail(r, "tables", report.Tables)
	if report.Migrated {
		s.log.Info("database migrated", "engine", out.Engine, "location", out.Location, "rows", report.Rows, "tables", report.Tables)
	}
	writeJSON(w, http.StatusOK, out)
}
