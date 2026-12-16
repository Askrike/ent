package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const sandboxAccessKey = "sandbox_access"

type sandboxAccessSetting struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) sandboxAccessEnabled(ctx context.Context, userID string) bool {
	var setting sandboxAccessSetting
	s.userSetting(ctx, userID, sandboxAccessKey, &setting)
	return setting.Enabled
}

func (s *Server) handleSetSandboxAccess(w http.ResponseWriter, r *http.Request) {
	var req api.SandboxAccessSettings
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	userID := currentUserID(r)
	if err := s.setUserSetting(r.Context(), userID, sandboxAccessKey, sandboxAccessSetting{Enabled: req.Enabled}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !req.Enabled {
		if err := s.store.DeleteUserSandboxTokens(r.Context(), userID); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	go s.reconfigureUser(userID)
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) sandboxTokenFor(id string) string {
	return "ent_" + s.sign("sandbox-token", id)
}

func (s *Server) sandboxToken(ctx context.Context, rec store.SandboxRecord) (string, error) {
	if rec.Clean {
		return "", errors.New(cleanRefusal)
	}
	id, err := s.store.SandboxTokenID(ctx, rec.ID)
	if err == nil {
		raw := s.sandboxTokenFor(id)
		if err := s.store.SetSandboxTokenHash(ctx, id, raw[:10], hashToken(raw)); err != nil {
			return "", err
		}
		return raw, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	id = randomID(10)
	raw := s.sandboxTokenFor(id)
	t := api.APIToken{ID: id, Name: "sandbox " + rec.Name, Prefix: raw[:10], CreatedAt: time.Now().UTC()}
	if err := s.store.CreateSandboxToken(ctx, t, hashToken(raw), rec.ID); err != nil {
		return "", err
	}
	return raw, nil
}

const installCLIBinary = `case "$(uname -m)" in aarch64|arm64) arch=arm64 ;; *) arch=amd64 ;; esac
download=$(mktemp /usr/local/bin/.ent.XXXXXX)
curl -fsSL --retry 3 --retry-all-errors -z /usr/local/bin/ent -o "$download" "$ENT_URL/download/ent-linux-$arch" || true
if [ -s "$download" ]; then install -m 0755 "$download" /usr/local/bin/ent; fi
rm -f "$download"
test -x /usr/local/bin/ent`

const installCLI = installCLIBinary + `
if [ -x /usr/local/bin/ent ]; then sudo -u user -H /usr/local/bin/ent skills install --force >/dev/null 2>&1 || true; fi`

func (s *Server) addSandboxAccess(ctx context.Context, rec store.SandboxRecord, cfg *agentproto.Configure) (mcp any) {
	if !s.sandboxAccessEnabled(ctx, rec.UserID) && !rec.Admin {
		return nil
	}
	token, err := s.sandboxToken(ctx, rec)
	if err != nil {
		s.log.Warn("sandbox token", "sandbox", rec.Name, "err", err)
		return nil
	}
	cfg.Env["ENT_SANDBOX_TOKEN"] = token
	cfg.Commands = append(cfg.Commands, "ENT_URL="+shellQuote(s.cfg.BaseURL)+"\n"+installCLI)
	return map[string]any{
		"type":    "stdio",
		"command": "/usr/local/bin/ent",
		"args":    []string{"mcp"},
	}
}

const sandboxAccessNote = `
## More sandboxes

You can create and manage more sandboxes. The ` + "`ent`" + ` CLI, the ` + "`ent`" + ` MCP server and the ent skills are installed and signed in with a token that belongs to this sandbox. It can only see and manage sandboxes created from here (and the ones they create), so ` + "`ent ls`" + ` starts out empty. Use this to fan out work: ` + "`ent new`" + `, ` + "`ent exec`" + `, ` + "`ent sessions start -s <sandbox> --wait`" + `, and delete sandboxes you no longer need with ` + "`ent rm --yes`" + `.
`

const adminSandboxNote = `
## Admin sandbox

This sandbox is an admin sandbox. The ` + "`ent`" + ` CLI, the ` + "`ent`" + ` MCP server and the ent skills are installed and signed in with a token that has full access to the whole account: every sandbox, the settings, API tokens, users and workers. To use the dashboard in a browser, run ` + "`ent dashboard-link`" + ` and open the printed URL with the browser tools. The link works once, expires after a minute and signs in without a password. Be careful with destructive changes, since they affect the user's real instance.
`

const memberAdminSandboxNote = `
## Admin sandbox

This sandbox is an admin sandbox. The ` + "`ent`" + ` CLI, the ` + "`ent`" + ` MCP server and the ent skills are installed and signed in with a token that has full access to the user's ent account: all of their sandboxes, their settings and API tokens. To use the dashboard in a browser, run ` + "`ent dashboard-link`" + ` and open the printed URL with the browser tools. The link works once, expires after a minute and signs in without a password. Be careful with destructive changes, since they affect the user's real sandboxes.
`

func sandboxAccessMemory(enabled, admin, ownerIsAdmin bool) string {
	switch {
	case admin && ownerIsAdmin:
		return adminSandboxNote
	case admin:
		return memberAdminSandboxNote
	case enabled:
		return sandboxAccessNote
	}
	return ""
}
