package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	claudeAccountsSetting = "claude_accounts"
	legacyClaudeSetting   = "claude"
)

type claudeSecret struct {
	ID        string     `json:"id"`
	Label     string     `json:"label,omitempty"`
	Token     string     `json:"token"`
	Kind      string     `json:"kind"`
	Account   string     `json:"account,omitempty"`
	UpdatedAt time.Time  `json:"updatedAt"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

type claudeAccountSet struct {
	Active     string                     `json:"active"`
	Accounts   []claudeSecret             `json:"accounts"`
	AutoSwitch bool                       `json:"autoSwitch,omitempty"`
	LastSwitch *api.ClaudeAutoSwitchEvent `json:"lastSwitch,omitempty"`
}

func (c claudeSecret) integration() api.ClaudeIntegration {
	if c.Token == "" {
		return api.ClaudeIntegration{}
	}
	t := c.UpdatedAt
	return api.ClaudeIntegration{Configured: true, ID: c.ID, Label: c.Label, Kind: c.Kind, Hint: tokenHint(c.Token), Account: c.Account, UpdatedAt: &t, ExpiresAt: c.ExpiresAt}
}

func (set claudeAccountSet) active() (claudeSecret, bool) {
	for _, a := range set.Accounts {
		if a.ID == set.Active {
			return a, true
		}
	}
	return claudeSecret{}, false
}

func (set claudeAccountSet) index(id string) int {
	return slices.IndexFunc(set.Accounts, func(a claudeSecret) bool { return a.ID == id })
}

func (set *claudeAccountSet) add(secret claudeSecret, activate bool) claudeSecret {
	i := -1
	if secret.Account != "" {
		i = slices.IndexFunc(set.Accounts, func(a claudeSecret) bool { return strings.EqualFold(a.Account, secret.Account) })
	}
	if i < 0 {
		i = slices.IndexFunc(set.Accounts, func(a claudeSecret) bool { return a.Token == secret.Token })
	}
	if i >= 0 {
		existing := set.Accounts[i]
		secret.ID = existing.ID
		if secret.Label == "" {
			secret.Label = existing.Label
		}
		if secret.Account == "" {
			secret.Account = existing.Account
		}
		set.Accounts[i] = secret
	} else {
		if secret.ID == "" {
			secret.ID = randomURLSafe(6)
		}
		set.Accounts = append(set.Accounts, secret)
	}
	if activate || set.Active == "" || set.index(set.Active) < 0 {
		set.Active = secret.ID
	}
	return secret
}

func (set *claudeAccountSet) move(from, to int) {
	to = max(0, min(to, len(set.Accounts)-1))
	a := set.Accounts[from]
	set.Accounts = slices.Insert(slices.Delete(set.Accounts, from, from+1), to, a)
}

func (set *claudeAccountSet) remove(id string) bool {
	i := set.index(id)
	if i < 0 {
		return false
	}
	set.Accounts = slices.Delete(set.Accounts, i, i+1)
	if set.Active == id {
		set.Active = ""
		if len(set.Accounts) > 0 {
			set.Active = set.Accounts[0].ID
		}
	}
	return true
}

func (s *Server) claudeAccounts(ctx context.Context, userID string) (claudeAccountSet, error) {
	var set claudeAccountSet
	found, err := s.store.SettingJSON(ctx, store.UserSettingKey(userID, claudeAccountsSetting), &set)
	if err != nil || found {
		return set, err
	}
	var legacy claudeSecret
	if found, err := s.store.SettingJSON(ctx, store.UserSettingKey(userID, legacyClaudeSetting), &legacy); err != nil || !found || legacy.Token == "" {
		return set, err
	}
	legacy.ID = stableClaudeID(legacy.Token)
	set.add(legacy, true)
	return set, nil
}

func stableClaudeID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:6])
}

func (s *Server) saveClaudeAccounts(ctx context.Context, userID string, set claudeAccountSet) error {
	if err := s.store.SetSettingJSON(ctx, store.UserSettingKey(userID, claudeAccountsSetting), set); err != nil {
		return err
	}
	s.store.DeleteSetting(ctx, store.UserSettingKey(userID, legacyClaudeSetting))
	go s.reconfigureUser(userID)
	return nil
}

func (s *Server) activeClaude(ctx context.Context, userID string) (claudeSecret, bool) {
	set, err := s.claudeAccounts(ctx, userID)
	if err != nil {
		return claudeSecret{}, false
	}
	return set.active()
}

func (s *Server) addClaudeAccount(ctx context.Context, userID string, secret claudeSecret, activate bool) (claudeSecret, error) {
	s.claudeMu.Lock()
	defer s.claudeMu.Unlock()
	set, err := s.claudeAccounts(ctx, userID)
	if err != nil {
		return secret, err
	}
	saved := set.add(secret, activate)
	s.claudeUsage.forget(saved.ID)
	return saved, s.saveClaudeAccounts(ctx, userID, set)
}

var errNoClaudeAccount = errors.New("no Claude account with that id")

func (s *Server) changeClaudeAccounts(ctx context.Context, userID string, change func(*claudeAccountSet) error) (claudeAccountSet, error) {
	s.claudeMu.Lock()
	defer s.claudeMu.Unlock()
	set, err := s.claudeAccounts(ctx, userID)
	if err != nil {
		return set, err
	}
	if err := change(&set); err != nil {
		return set, err
	}
	return set, s.saveClaudeAccounts(ctx, userID, set)
}

func (s *Server) claudeAccountList(ctx context.Context, set claudeAccountSet, withUsage, refresh bool) []api.ClaudeAccount {
	out := make([]api.ClaudeAccount, len(set.Accounts))
	var wg sync.WaitGroup
	for i, a := range set.Accounts {
		out[i] = api.ClaudeAccount{ID: a.ID, Label: a.Label, Account: a.Account, Hint: tokenHint(a.Token), Kind: a.Kind, Active: a.ID == set.Active, UpdatedAt: a.UpdatedAt, ExpiresAt: a.ExpiresAt}
		if !withUsage {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			usage := s.claudeUsage.get(ctx, a, refresh)
			out[i].Usage = &usage
		}()
	}
	wg.Wait()
	return out
}

func (s *Server) handleListClaudeAccounts(w http.ResponseWriter, r *http.Request) {
	set, err := s.claudeAccounts(r.Context(), currentUserID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	q := r.URL.Query()
	withUsage := q.Get("usage") != "0" && q.Get("usage") != "false"
	writeJSON(w, http.StatusOK, s.claudeAccountList(r.Context(), set, withUsage, q.Get("refresh") == "1" || q.Get("refresh") == "true"))
}

func (s *Server) handleActivateClaudeAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	set, err := s.changeClaudeAccounts(r.Context(), currentUserID(r), func(set *claudeAccountSet) error {
		if set.index(id) < 0 {
			return errNoClaudeAccount
		}
		set.Active = id
		return nil
	})
	s.writeClaudeAccountsResult(w, r, set, err)
}

func (s *Server) handleUpdateClaudeAccount(w http.ResponseWriter, r *http.Request) {
	var req api.ClaudeAccountUpdate
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	set, err := s.changeClaudeAccounts(r.Context(), currentUserID(r), func(set *claudeAccountSet) error {
		i := set.index(id)
		if i < 0 {
			return errNoClaudeAccount
		}
		if req.Label != nil {
			set.Accounts[i].Label = strings.TrimSpace(*req.Label)
		}
		if req.Position != nil {
			set.move(i, *req.Position-1)
		}
		return nil
	})
	s.writeClaudeAccountsResult(w, r, set, err)
}

func (s *Server) handleDeleteClaudeAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	set, err := s.changeClaudeAccounts(r.Context(), currentUserID(r), func(set *claudeAccountSet) error {
		if !set.remove(id) {
			return errNoClaudeAccount
		}
		return nil
	})
	if err == nil {
		s.claudeUsage.forget(id)
	}
	s.writeClaudeAccountsResult(w, r, set, err)
}

func (s *Server) writeClaudeAccountsResult(w http.ResponseWriter, r *http.Request, set claudeAccountSet, err error) {
	switch {
	case errors.Is(err, errNoClaudeAccount):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, s.claudeAccountList(r.Context(), set, false, false))
	}
}
