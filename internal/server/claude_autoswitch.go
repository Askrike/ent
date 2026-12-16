package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	claudeAutoSwitchEvery       = time.Minute
	claudeAutoSwitchAt          = 90.0
	claudeAutoSwitchMinHeadroom = 5.0
	claudeAutoSwitchParallel    = 8
	claudeLimitReached          = 100.0
)

type claudeLoad struct {
	known    bool
	signedIn bool
	percent  float64
	window   string
}

func claudeLoadOf(usage api.ClaudeUsage) claudeLoad {
	if usage.Status == "unauthorized" {
		return claudeLoad{known: true}
	}
	load := claudeLoad{known: len(usage.Windows) > 0, signedIn: true}
	for _, w := range usage.Windows {
		if w.Utilization > load.percent || load.window == "" {
			load.percent, load.window = w.Utilization, w.Label
		}
	}
	if usage.Status == "rejected" {
		load.known = true
		load.percent = math.Max(load.percent, claudeLimitReached)
	}
	return load
}

func (l claudeLoad) dueForSwitch() bool {
	return l.known && (!l.signedIn || l.percent >= claudeAutoSwitchAt)
}

func (l claudeLoad) usable() bool {
	return l.known && l.signedIn && l.percent < claudeLimitReached
}

func (l claudeLoad) describe() string {
	switch {
	case !l.signedIn:
		return "Claude no longer accepts its sign-in"
	case l.window == "":
		return "it reached its usage limit"
	default:
		return fmt.Sprintf("%s was at %d%%", l.window, int(math.Round(l.percent)))
	}
}

type claudeSwitchChoice struct {
	to     string
	reason string
}

func chooseClaudeAccount(set claudeAccountSet, loads map[string]claudeLoad) (claudeSwitchChoice, bool) {
	current := loads[set.Active]
	if !current.dueForSwitch() {
		return claudeSwitchChoice{}, false
	}
	start := set.index(set.Active)
	var next []string
	for i := 1; i <= len(set.Accounts); i++ {
		id := set.Accounts[(start+i+len(set.Accounts))%len(set.Accounts)].ID
		if id != set.Active {
			next = append(next, id)
		}
	}
	for _, id := range next {
		if load, ok := loads[id]; ok && load.usable() && !load.dueForSwitch() {
			return claudeSwitchChoice{to: id, reason: current.describe()}, true
		}
	}
	for _, id := range next {
		load, ok := loads[id]
		if !ok || !load.usable() {
			continue
		}
		if current.usable() && current.percent-load.percent < claudeAutoSwitchMinHeadroom {
			continue
		}
		return claudeSwitchChoice{to: id, reason: current.describe()}, true
	}
	return claudeSwitchChoice{}, false
}

func (s *Server) claudeAutoSwitchLoop(ctx context.Context) {
	tick := time.NewTicker(claudeAutoSwitchEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.balanceClaudeAccounts(ctx)
		}
	}
}

func (s *Server) balanceClaudeAccounts(ctx context.Context) {
	users, err := s.usersWithRunningSandboxes(ctx)
	if err != nil {
		s.log.Warn("claude auto-switch: listing sandboxes failed", "err", err)
		return
	}
	limit := make(chan struct{}, claudeAutoSwitchParallel)
	var wg sync.WaitGroup
	for userID := range users {
		wg.Add(1)
		limit <- struct{}{}
		go func() {
			defer func() { <-limit; wg.Done() }()
			s.balanceUserClaude(ctx, userID)
		}()
	}
	wg.Wait()
}

func (s *Server) usersWithRunningSandboxes(ctx context.Context) (map[string]bool, error) {
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return nil, err
	}
	users := map[string]bool{}
	for _, rec := range recs {
		if rec.State == api.SandboxRunning && rec.UserID != "" {
			users[rec.UserID] = true
		}
	}
	return users, nil
}

func (s *Server) balanceUserClaude(ctx context.Context, userID string) {
	set, err := s.claudeAccounts(ctx, userID)
	if err != nil || !set.AutoSwitch || len(set.Accounts) < 2 {
		return
	}
	active, ok := set.active()
	if !ok {
		return
	}
	loads := map[string]claudeLoad{active.ID: claudeLoadOf(s.claudeUsage.get(ctx, active, false))}
	if !loads[active.ID].dueForSwitch() {
		return
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range set.Accounts {
		if a.ID == active.ID {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			load := claudeLoadOf(s.claudeUsage.get(ctx, a, false))
			mu.Lock()
			loads[a.ID] = load
			mu.Unlock()
		}()
	}
	wg.Wait()
	choice, ok := chooseClaudeAccount(set, loads)
	if !ok {
		return
	}
	s.autoSwitchClaude(ctx, userID, active.ID, choice)
}

func (s *Server) autoSwitchClaude(ctx context.Context, userID, from string, choice claudeSwitchChoice) {
	_, err := s.changeClaudeAccounts(ctx, userID, func(set *claudeAccountSet) error {
		if !set.AutoSwitch || set.Active != from || set.index(choice.to) < 0 {
			return errClaudeSwitchStale
		}
		set.Active = choice.to
		set.LastSwitch = &api.ClaudeAutoSwitchEvent{From: from, To: choice.to, At: time.Now().UTC(), Reason: choice.reason}
		return nil
	})
	switch {
	case errors.Is(err, errClaudeSwitchStale):
	case err != nil:
		s.log.Warn("claude auto-switch failed", "user", userID, "err", err)
	default:
		s.log.Info("claude auto-switch", "user", userID, "from", from, "to", choice.to, "reason", choice.reason)
	}
}

var errClaudeSwitchStale = errors.New("the Claude accounts changed before the switch")

func (set claudeAccountSet) autoSwitchSettings() api.ClaudeAutoSwitch {
	out := api.ClaudeAutoSwitch{Enabled: set.AutoSwitch}
	if set.LastSwitch != nil && set.index(set.LastSwitch.From) >= 0 && set.index(set.LastSwitch.To) >= 0 {
		last := *set.LastSwitch
		out.LastSwitch = &last
	}
	return out
}

func (s *Server) handleSetClaudeAutoSwitch(w http.ResponseWriter, r *http.Request) {
	var req api.ClaudeAutoSwitch
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	set, err := s.changeClaudeAccounts(r.Context(), currentUserID(r), func(set *claudeAccountSet) error {
		set.AutoSwitch = req.Enabled
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, set.autoSwitchSettings())
}
