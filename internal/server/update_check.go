package server

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/release"
	"github.com/Askrike/ent/internal/serverupdate"
	"github.com/Askrike/ent/internal/version"
)

const (
	updateCheckDelay    = 2 * time.Minute
	updateCheckInterval = 6 * time.Hour
	updateSettingKey    = "server-update"
	installingFor       = 10 * time.Minute
)

type updateState struct {
	Channel        string    `json:"channel"`
	Latest         string    `json:"latest,omitempty"`
	LatestCommit   string    `json:"latestCommit,omitempty"`
	Available      bool      `json:"available"`
	CheckedAt      time.Time `json:"checkedAt"`
	Error          string    `json:"error,omitempty"`
	NotifiedCommit string    `json:"notifiedCommit,omitempty"`
}

var (
	updateMu         sync.Mutex
	updateInstalling time.Time
	runningBuild     = version.Build
)

type updateSource struct {
	channel   string
	from      string
	publicKey string
}

func (s *Server) updateSource() updateSource {
	src := updateSource{channel: s.cfg.UpdateChannel, from: s.cfg.UpdateFrom, publicKey: s.cfg.UpdatePublicKey}
	if serverupdate.TimerInstalled() {
		channel, from, key := serverupdate.TimerSettings()
		src.channel, src.from = cmpOr(channel, "stable"), cmpOr(from, src.from)
		if key != "" {
			src.publicKey = key
		}
	}
	if src.channel == "" {
		src.channel = "stable"
	}
	if src.publicKey == "" {
		src.publicKey = release.PublicKey
	}
	return src
}

func updateCheckable(channel, publicKey string) bool {
	return channel != "off" && strings.TrimSpace(publicKey) != "" && version.Version != "dev"
}

func installMethod() string {
	if serverupdate.TimerInstalled() {
		return "timer"
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "docker"
	}
	return "manual"
}

func updateCommand(method, channel, baseURL string) string {
	switch method {
	case "timer":
		return ""
	case "docker":
		host := strings.TrimPrefix(strings.TrimPrefix(baseURL, "https://"), "http://")
		host, _, _ = strings.Cut(host, "/")
		return "curl -fsSL https://raw.githubusercontent.com/Askrike/ent/main/deploy/install-server.sh | sudo sh -s -- " + host
	}
	if channel == "stable" {
		return "sudo ent server update"
	}
	return "sudo ent server update --channel " + channel
}

func updateAvailable(m serverupdate.Manifest, commit string, at time.Time) bool {
	return serverupdate.Newer(m, serverupdate.Deployed{Commit: commit, Time: at.Unix()}, true) == nil
}

func (s *Server) updateCheckLoop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(updateCheckDelay):
	}
	for {
		s.checkForUpdate(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(updateCheckInterval):
		}
	}
}

func (s *Server) checkForUpdate(ctx context.Context) {
	src := s.updateSource()
	if !updateCheckable(src.channel, src.publicKey) {
		return
	}
	commit, at, ok := runningBuild()
	if !ok {
		return
	}
	var prev updateState
	s.store.SettingJSON(ctx, updateSettingKey, &prev)
	next := updateState{Channel: src.channel, CheckedAt: time.Now().UTC(), NotifiedCommit: prev.NotifiedCommit}
	source := serverupdate.GitHubSource("Askrike/ent", src.channel)
	if src.from != "" {
		source = serverupdate.Source{BaseURL: strings.TrimRight(src.from, "/")}
	}
	checkCtx, cancel := context.WithTimeout(ctx, time.Minute)
	m, err := source.Manifest(checkCtx, src.publicKey)
	cancel()
	if err != nil {
		next.Error = err.Error()
		next.Latest, next.LatestCommit, next.Available = prev.Latest, prev.LatestCommit, prev.Available && prev.Channel == src.channel
	} else {
		next.Latest, next.LatestCommit = m.Version, m.Commit
		next.Available = updateAvailable(m, commit, at)
	}
	if next.Available && next.LatestCommit != "" && next.NotifiedCommit != next.LatestCommit {
		s.notifyAdminsOfUpdate(ctx, next.Latest)
		next.NotifiedCommit = next.LatestCommit
	}
	if err := s.store.SetSettingJSON(ctx, updateSettingKey, next); err != nil {
		log.Printf("could not save the update check: %v", err)
	}
}

func (s *Server) notifyAdminsOfUpdate(ctx context.Context, latest string) {
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil {
		return
	}
	msg := pushMessage{Title: "ent " + latest + " is available", Body: "This server runs " + version.Version + ". See Admin for how to update.", URL: "/admin", Tag: "server-update"}
	admins := map[string]bool{}
	for _, sub := range subs {
		admin, seen := admins[sub.UserID]
		if !seen {
			u, err := s.store.User(ctx, sub.UserID)
			admin = err == nil && u.Admin
			admins[sub.UserID] = admin
		}
		if admin {
			s.deliver(ctx, sub, msg)
		}
	}
}

func (s *Server) serverUpdateView(ctx context.Context) *api.ServerUpdate {
	src := s.updateSource()
	if !updateCheckable(src.channel, src.publicKey) {
		return nil
	}
	var st updateState
	s.store.SettingJSON(ctx, updateSettingKey, &st)
	out := &api.ServerUpdate{Channel: src.channel, Current: version.Version, Install: installMethod()}
	out.Command = updateCommand(out.Install, src.channel, s.cfg.BaseURL)
	if !st.CheckedAt.IsZero() && st.Channel == src.channel {
		out.Latest, out.LatestCommit, out.Available, out.Error = st.Latest, st.LatestCommit, st.Available, st.Error
		checked := st.CheckedAt
		out.CheckedAt = &checked
	}
	updateMu.Lock()
	out.Installing = !updateInstalling.IsZero() && time.Since(updateInstalling) < installingFor
	updateMu.Unlock()
	return out
}

func (s *Server) handleInstallUpdate(w http.ResponseWriter, r *http.Request) {
	if installMethod() != "timer" {
		writeError(w, http.StatusConflict, "this server does not update itself: install the timer with ent server update --install-timer 5m, or update it by hand")
		return
	}
	updateMu.Lock()
	defer updateMu.Unlock()
	if err := serverupdate.StartUpdate(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updateInstalling = time.Now()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleGetUpdate(w http.ResponseWriter, r *http.Request) {
	src := s.updateSource()
	if !updateCheckable(src.channel, src.publicKey) {
		writeError(w, http.StatusNotFound, "this server does not check for updates")
		return
	}
	if r.URL.Query().Get("check") == "1" {
		s.checkForUpdate(r.Context())
	}
	writeJSON(w, http.StatusOK, s.serverUpdateView(r.Context()))
}
