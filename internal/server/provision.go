package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func (s *Server) provision(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if s.configureWhileRunning(ctx, id) == nil {
		s.startSetup(id)
	}
}

func (s *Server) configureWhileRunning(ctx context.Context, id string) error {
	for {
		rec, err := s.store.Sandbox(ctx, id)
		if err != nil {
			return err
		}
		if rec.State != api.SandboxRunning {
			return fmt.Errorf("%s is %s", rec.Name, rec.State)
		}
		err = s.configure(ctx, rec)
		if err == nil {
			if !rec.Provisioned {
				s.store.SetSandboxProvisioned(ctx, id)
			}
			s.log.Info("sandbox configured", "sandbox", rec.Name)
			return nil
		}
		s.log.Warn("configure failed, retrying", "sandbox", rec.Name, "err", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("could not configure %s: %w", rec.Name, err)
		case <-time.After(3 * time.Second):
		}
	}
}

func (s *Server) configure(ctx context.Context, rec store.SandboxRecord) error {
	cfg, err := s.buildConfigure(ctx, rec)
	if err != nil {
		return err
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := s.hub.DialAgent(dctx, rec.ID, agentproto.Request{Op: agentproto.OpConfigure, Configure: cfg})
	if err != nil {
		return err
	}
	conn.Close()
	return nil
}

func (s *Server) buildConfigure(ctx context.Context, rec store.SandboxRecord) (*agentproto.Configure, error) {
	owner, err := s.store.User(ctx, rec.UserID)
	if err != nil {
		return nil, fmt.Errorf("sandbox owner: %w", err)
	}
	env := map[string]string{}
	vars, err := s.store.EnvVars(ctx, owner.ID)
	if err != nil {
		return nil, err
	}
	for _, v := range vars {
		env[v.Key] = v.Value
	}
	for k, v := range rec.Env {
		env[k] = v
	}
	env["BAT_SANDBOX_ID"] = rec.ID
	env["BAT_SANDBOX_NAME"] = rec.Name
	env["BAT_URL"] = s.cfg.BaseURL
	env["BAT_PREVIEW_DOMAIN"] = s.cfg.PreviewDomain
	maps.Copy(env, devServerHostEnv(s.cfg.PreviewDomain))
	env["DISPLAY"] = ":1"

	cfg := &agentproto.Configure{Env: env}
	claude, _ := s.activeClaude(ctx, owner.ID)
	cfg.Files = append(cfg.Files, claudeCredentialFiles(claude)...)
	cfg.Commands = append(cfg.Commands, sandboxClaudeSync.script())

	browser := s.browserEnabled(ctx, owner.ID)
	desktop := s.desktopEnabled(ctx, owner.ID)
	var browserMCP, desktopMCP any
	if desktop {
		desktopMCP = map[string]any{
			"type":    "stdio",
			"command": "/usr/local/bin/bat-agent",
			"args":    []string{"desktop-mcp"},
		}
	}
	if browser {
		browserMCP = map[string]any{
			"type":    "stdio",
			"command": "/usr/local/bin/bat-browser-mcp",
			"args":    []string{},
		}
	}
	mcpServers := map[string]any{"browser": browserMCP, "desktop": desktopMCP}
	if batMCP := s.addSandboxAccess(ctx, rec, cfg); batMCP != nil {
		mcpServers["bat"] = batMCP
	}
	claudeJSON, _ := json.Marshal(map[string]any{
		"hasCompletedOnboarding":        true,
		"bypassPermissionsModeAccepted": nil,
		"hasSeenAutoModeEntryWarning":   true,
		"autoUpdates":                   false,
		"projects":                      trustedProjects(rec.Repos),
		"mcpServers":                    mcpServers,
	})
	cfg.Files = append(cfg.Files, agentproto.File{Path: "/home/user/.claude.json", Mode: 0o600, Owner: "user", Content: claudeJSON, MergeJSON: true})

	settingsJSON, _ := json.Marshal(map[string]any{
		"permissions": map[string]any{
			"defaultMode":           "auto",
			"additionalDirectories": []string{"/"},
		},
		"skipAutoPermissionPrompt":          true,
		"skipDangerousModePermissionPrompt": nil,
		"env": map[string]string{
			"DISABLE_AUTOUPDATER": "1",
		},
	})
	cfg.Files = append(cfg.Files, agentproto.File{Path: "/home/user/.claude/settings.json", Mode: 0o644, Owner: "user", Content: settingsJSON, MergeJSON: true})

	cfg.Files = append(cfg.Files, agentproto.File{Path: "/etc/claude-code/CLAUDE.md", Mode: 0o644, Content: []byte(sandboxMemory(browser, desktop) + sandboxAccessMemory(mcpServers["bat"] != nil, rec.Admin, owner.Admin))})

	var ident api.GitIdentity
	s.userSetting(ctx, owner.ID, "git", &ident)
	_, appFound := s.githubApp(ctx)
	var pat githubPAT
	patFound := s.userSetting(ctx, owner.ID, githubPATSetting, &pat) && pat.Token != ""
	account, accountID := owner.Login, owner.GitHubID
	if accountID == 0 && patFound {
		account, accountID = pat.Account, pat.ID
	}
	if ident.Name == "" && account != "" {
		ident.Name = account
		if accountID != 0 {
			ident.Email = fmt.Sprintf("%d+%s@users.noreply.github.com", accountID, account)
		}
	}
	var gitconfig strings.Builder
	if ident.Name != "" || ident.Email != "" {
		gitconfig.WriteString("[user]\n")
		if ident.Name != "" {
			fmt.Fprintf(&gitconfig, "\tname = %s\n", ident.Name)
		}
		if ident.Email != "" {
			fmt.Fprintf(&gitconfig, "\temail = %s\n", ident.Email)
		}
	}
	gitconfig.WriteString("[init]\n\tdefaultBranch = main\n[pull]\n\trebase = false\n[safe]\n\tdirectory = *\n")
	if appFound || patFound {
		gitconfig.WriteString("[credential \"https://github.com\"]\n\thelper = \n\thelper = /usr/local/bin/bat-agent git-credential\n\tuseHttpPath = true\n")
		gitconfig.WriteString("[url \"https://github.com/\"]\n\tinsteadOf = git@github.com:\n\tinsteadOf = ssh://git@github.com/\n")
	}
	cfg.Files = append(cfg.Files, agentproto.File{Path: "/etc/gitconfig", Mode: 0o644, Content: []byte(gitconfig.String())})

	if !rec.Provisioned {
		for _, repo := range rec.Repos {
			name := repo[strings.LastIndex(repo, "/")+1:]
			cfg.Commands = append(cfg.Commands, fmt.Sprintf("[ -d /home/user/%s ] || sudo -u user -H git clone https://github.com/%s.git /home/user/%s", shellQuote(name), shellQuote(repo), shellQuote(name)))
		}
	}
	return cfg, nil
}

func devServerHostEnv(previewDomain string) map[string]string {
	if previewDomain == "" {
		return nil
	}
	hosts := "." + previewDomain
	return map[string]string{
		"__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS": hosts,
		"RAILS_DEVELOPMENT_HOSTS":                hosts,
	}
}

func trustedProjects(repos []string) map[string]any {
	trusted := map[string]any{"hasTrustDialogAccepted": true, "hasCompletedProjectOnboarding": true}
	projects := map[string]any{"/home/user": trusted}
	for _, repo := range repos {
		projects["/home/user/"+repo[strings.LastIndex(repo, "/")+1:]] = trusted
	}
	return projects
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func (s *Server) reconfigureAll() {
	s.reconfigureUser("")
}

func (s *Server) reconfigureUser(userID string) {
	ctx := context.Background()
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return
	}
	if userID != "" {
		recs, err = s.store.ListUserSandboxes(ctx, userID)
		if err != nil {
			return
		}
	}
	for _, rec := range recs {
		if rec.State == api.SandboxRunning {
			go func(rec store.SandboxRecord) {
				if err := s.configure(ctx, rec); err != nil {
					s.log.Warn("reconfigure failed", "sandbox", rec.Name, "err", err)
				}
			}(rec)
		}
	}
}
