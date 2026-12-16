package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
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
	Source         string    `json:"source,omitempty"`
	Channel        string    `json:"channel"`
	Latest         string    `json:"latest,omitempty"`
	LatestCommit   string    `json:"latestCommit,omitempty"`
	Behind         int       `json:"behind,omitempty"`
	Available      bool      `json:"available"`
	CheckedAt      time.Time `json:"checkedAt"`
	Error          string    `json:"error,omitempty"`
	NotifiedCommit string    `json:"notifiedCommit,omitempty"`
}

const (
	updateRepo        = "Askrike/ent"
	updateRepoURL     = "https://github.com/" + updateRepo
	workerUpdatingFor = 5 * time.Minute
)

var (
	updateMu         sync.Mutex
	updateInstalling time.Time
	workersUpdating  = map[string]time.Time{}
	runningBuild     = version.Build
	runningCommit    = version.Commit
)

type updateSource struct {
	channel   string
	from      string
	publicKey string
}

func (src updateSource) kind() string {
	switch {
	case src.channel == "off" || version.Version == "dev":
		return ""
	case updateCheckable(src.channel, src.publicKey):
		return "release"
	case runningCommit() != "":
		return "main"
	}
	return ""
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
	case "timer", "source":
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
	kind := src.kind()
	if kind == "" {
		return
	}
	var prev updateState
	s.store.SettingJSON(ctx, updateSettingKey, &prev)
	next := updateState{Source: kind, Channel: src.channel, CheckedAt: time.Now().UTC(), NotifiedCommit: prev.NotifiedCommit}
	checkCtx, cancel := context.WithTimeout(ctx, time.Minute)
	var err error
	if kind == "main" {
		next.Channel = "main"
		var latest string
		latest, next.Behind, err = mainBranchAhead(checkCtx, runningCommit())
		if err == nil {
			next.Latest, next.LatestCommit, next.Available = shortCommit(latest), latest, next.Behind > 0
		}
	} else {
		commit, at, ok := runningBuild()
		if !ok {
			cancel()
			return
		}
		source := serverupdate.GitHubSource(updateRepo, src.channel)
		if src.from != "" {
			source = serverupdate.Source{BaseURL: strings.TrimRight(src.from, "/")}
		}
		var m serverupdate.Manifest
		if m, err = source.Manifest(checkCtx, src.publicKey); err == nil {
			next.Latest, next.LatestCommit = m.Version, m.Commit
			next.Available = updateAvailable(m, commit, at)
		}
	}
	cancel()
	if err != nil {
		next.Error = err.Error()
		same := prev.Channel == next.Channel && prev.Source == next.Source
		next.Latest, next.LatestCommit, next.Behind, next.Available = prev.Latest, prev.LatestCommit, prev.Behind, prev.Available && same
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

func (s *Server) serverUpdateView(ctx context.Context, nodes []api.Node) *api.ServerUpdate {
	src := s.updateSource()
	kind := src.kind()
	out := &api.ServerUpdate{Source: kind, Repo: updateRepoURL, Channel: src.channel, Current: version.Version, CurrentCommit: runningCommit(), Install: installMethod()}
	if kind == "main" {
		out.Channel, out.Install = "main", "source"
	}
	if kind != "" {
		out.Command = updateCommand(out.Install, src.channel, s.cfg.BaseURL)
		var st updateState
		s.store.SettingJSON(ctx, updateSettingKey, &st)
		if !st.CheckedAt.IsZero() && st.Channel == out.Channel && cmpOr(st.Source, "release") == kind {
			out.Latest, out.LatestCommit, out.Behind, out.Available, out.Error = st.Latest, st.LatestCommit, st.Behind, st.Available, st.Error
			checked := st.CheckedAt
			out.CheckedAt = &checked
		}
	}
	updateMu.Lock()
	out.Installing = !updateInstalling.IsZero() && time.Since(updateInstalling) < installingFor
	out.Workers = workerBuilds(nodes, version.Version, out.CurrentCommit, workersUpdating, time.Now())
	updateMu.Unlock()
	if kind == "" && len(out.Workers) == 0 {
		return nil
	}
	return out
}

func workerBuilds(nodes []api.Node, cpVersion, cpCommit string, updating map[string]time.Time, now time.Time) []api.WorkerBuild {
	var out []api.WorkerBuild
	for _, n := range nodes {
		b := api.WorkerBuild{ID: n.ID, Name: n.Name, Online: n.Connected, Version: n.Info.Version, Commit: cmpOr(n.Info.Commit, version.CommitOf(n.Info.Version))}
		if b.Version != "" && cpVersion != "dev" {
			if b.Commit != "" && cpCommit != "" {
				b.Outdated = !version.SameCommit(b.Commit, cpCommit)
			} else {
				b.Outdated = b.Version != cpVersion
			}
		}
		if at, ok := updating[n.ID]; ok {
			if !b.Outdated || now.Sub(at) > workerUpdatingFor {
				delete(updating, n.ID)
			} else {
				b.Updating = true
			}
		}
		out = append(out, b)
	}
	return out
}

func (s *Server) updatesNeeded(ctx context.Context) int {
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		return 0
	}
	for i := range nodes {
		nodes[i].Connected = s.hub.Connected(nodes[i].ID)
	}
	view := s.serverUpdateView(ctx, nodes)
	if view == nil {
		return 0
	}
	n := 0
	if view.Available {
		n++
	}
	for _, w := range view.Workers {
		if w.Online && w.Outdated {
			n++
		}
	}
	return n
}

func shortCommit(c string) string {
	if len(c) > 7 {
		return c[:7]
	}
	return c
}

func mainBranchAhead(ctx context.Context, commit string) (string, int, error) {
	var head struct {
		SHA string `json:"sha"`
	}
	if err := githubGet(ctx, "/repos/"+updateRepo+"/commits/main", &head); err != nil {
		return "", 0, err
	}
	if version.SameCommit(head.SHA, commit) {
		return head.SHA, 0, nil
	}
	var cmp struct {
		Status  string `json:"status"`
		AheadBy int    `json:"ahead_by"`
	}
	if err := githubGet(ctx, "/repos/"+updateRepo+"/compare/"+url.PathEscape(commit)+"..."+head.SHA, &cmp); err != nil {
		return "", 0, fmt.Errorf("compare this server's commit %s with main: %w", shortCommit(commit), err)
	}
	return head.SHA, cmp.AheadBy, nil
}

func githubGet(ctx context.Context, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ent-server")
	resp, err := ghHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub answered %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(into)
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
	if r.URL.Query().Get("check") == "1" {
		s.checkForUpdate(r.Context())
	}
	nodes, err := s.listNodeViews(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	view := s.serverUpdateView(r.Context(), nodes)
	if view == nil {
		writeError(w, http.StatusNotFound, "this server does not check for updates")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleUpdateWorker(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.Node(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "worker not found")
		return
	}
	auditTarget(r, "worker", n.ID, n.Name)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	raw, err := s.hub.Request(ctx, n.ID, api.MsgUpdateWorker, struct{}{})
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "unknown request") {
			msg = "this worker runs a build from before Update now; it fetches the control plane's build by itself within 30 minutes, or update it by hand"
		}
		writeError(w, http.StatusBadGateway, msg)
		return
	}
	var res api.WorkerUpdateResult
	json.Unmarshal(raw, &res)
	if res.Started {
		updateMu.Lock()
		workersUpdating[n.ID] = time.Now()
		updateMu.Unlock()
	}
	writeJSON(w, http.StatusAccepted, res)
}
