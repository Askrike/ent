package server

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/anforsm/bat.dev/internal/api"
)

const fallbackSessionModel = "opus"

var modelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

type sessionModelSetting struct {
	Model *string `json:"model"`
}

func validModel(model string) bool {
	return model == "" || modelPattern.MatchString(model)
}

func (s *Server) defaultSessionModel(ctx context.Context, userID string) string {
	var setting sessionModelSetting
	s.userSetting(ctx, userID, "sessionModel", &setting)
	if setting.Model == nil {
		return fallbackSessionModel
	}
	return *setting.Model
}

func (s *Server) handleSetSessionModel(w http.ResponseWriter, r *http.Request) {
	var req api.SessionModelSettings
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Model = strings.TrimSpace(req.Model)
	if !validModel(req.Model) {
		writeError(w, http.StatusBadRequest, "invalid model")
		return
	}
	if err := s.setUserSetting(r.Context(), currentUserID(r), "sessionModel", sessionModelSetting{Model: &req.Model}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleSessionModel(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	var in api.SessionModel
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Model = strings.TrimSpace(in.Model)
	if in.Model == "" || !validModel(in.Model) {
		writeError(w, http.StatusBadRequest, "a valid model is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	pane, ok := s.livePane(ctx, w, rec.ID, sid)
	if !ok {
		return
	}
	if _, err := s.runInSandbox(ctx, rec.ID, tmuxPasteScript(pane, "/model "+in.Model), io.Discard); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
