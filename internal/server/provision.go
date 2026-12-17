package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/claudeplugin"
	"github.com/Askrike/ent/internal/sandboxtools"
	"github.com/Askrike/ent/internal/secretredact"
	"github.com/Askrike/ent/internal/store"
)

const (
	agentBinaryPath = "/usr/local/bin/ent-agent"
	entMCPServer    = "ent"
)

func (s *Server) provision(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if s.configureWhileRunning(ctx, id, true) == nil {
		s.startSetup(id)
	}
}

func (s *Server) configureWhileRunning(ctx context.Context, id string, boot bool) error {
	for {
		rec, err := s.store.Sandbox(ctx, id)
		if err != nil {
			return err
		}
		if rec.State != api.SandboxRunning {
			return fmt.Errorf("%s is %s", rec.Name, rec.State)
		}
		err = s.configureSandbox(ctx, rec, boot)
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
	return s.configureSandbox(ctx, rec, false)
}

func (s *Server) configureSandbox(ctx context.Context, rec store.SandboxRecord, boot bool) error {
	cfg, err := s.buildConfigure(ctx, rec)
	if err != nil {
		return err
	}
	cfg.Files = append(cfg.Files, claudeplugin.Files(agentBinaryPath)...)
	if boot {
		cfg.Commands = append(cfg.Commands, claudeplugin.InstallScript(agentBinaryPath))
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
	if !rec.Clean {
		vars, err := s.store.EnvVars(ctx, owner.ID)
		if err != nil {
			return nil, err
		}
		for _, v := range vars {
			env[v.Key] = v.Value
		}
	}
	for k, v := range rec.Env {
		env[k] = v
	}
	env["ENT_SANDBOX_ID"] = rec.ID
	env["ENT_SANDBOX_NAME"] = rec.Name
	env["ENT_URL"] = s.cfg.BaseURL
	env["ENT_PREVIEW_DOMAIN"] = s.cfg.PreviewDomain
	maps.Copy(env, devServerHostEnv(s.cfg.PreviewDomain))
	env["DISPLAY"] = ":1"

	cfg := &agentproto.Configure{Env: env}
	var claude claudeSecret
	if !rec.Clean {
		claude, _ = s.activeClaude(ctx, owner.ID)
	}
	cfg.Files = append(cfg.Files, claudeCredentialFiles(claude)...)
	cfg.Commands = append(cfg.Commands, sandboxClaudeSync.script())

	if rec.ToolEnabled(api.ToolAndroid) {
		env["ANDROID_SERIAL"] = sandboxtools.AndroidSerial
		env["AGENT_DEVICE_PLATFORM"] = "android"
	}
	mcpServers := toolMCPServers(rec)
	if command := missingToolsCommand(rec); command != "" {
		cfg.Commands = append(cfg.Commands, command)
	}
	if !rec.Clean {
		mcpServers[appsMCPServer] = stdioMCP("/usr/local/bin/ent-agent", "apps-mcp")
		if entMCP := s.addSandboxAccess(ctx, rec, cfg); entMCP != nil {
			mcpServers[entMCPServer] = entMCP
		}
	}
	claudeConfig := map[string]any{
		"hasCompletedOnboarding":        true,
		"bypassPermissionsModeAccepted": nil,
		"hasSeenAutoModeEntryWarning":   true,
		"autoUpdates":                   false,
		"projects":                      trustedProjects(rec.Repos),
		"mcpServers":                    mcpServers,
	}
	if answers := environmentAPIKeyAnswers(env[anthropicAPIKeyVar], claude.Token != ""); answers != nil {
		claudeConfig["customApiKeyResponses"] = answers
	}
	claudeJSON, _ := json.Marshal(claudeConfig)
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

	cfg.Files = append(cfg.Files, chromePolicyFiles()...)
	cfg.Files = append(cfg.Files, browserCLIShims()...)

	placeholders := sandboxPlaceholders(s.cfg.BaseURL, s.cfg.PreviewDomain, rec)
	cfg.Files = append(cfg.Files, sandboxSkillFiles(placeholders)...)
	cfg.Commands = append(cfg.Commands, "chown user:user "+sandboxSkillsDir)
	cfg.Files = append(cfg.Files, agentproto.File{Path: "/etc/claude-code/CLAUDE.md", Mode: 0o644, Content: []byte(placeholders.Replace(sandboxMemory(rec) + sandboxAccessMemory(mcpServers[entMCPServer] != nil, rec.Admin, owner.Admin)))})

	var ident api.GitIdentity
	var appFound, patFound bool
	var pat githubPAT
	if !rec.Clean {
		s.userSetting(ctx, owner.ID, "git", &ident)
		_, appFound = s.githubApp(ctx)
		patFound = s.userSetting(ctx, owner.ID, githubPATSetting, &pat) && pat.Token != ""
	}
	account, accountID := owner.Login, owner.GitHubID
	if rec.Clean {
		account, accountID = "", 0
	}
	if accountID == 0 && patFound {
		account, accountID = pat.Account, pat.ID
	}
	if ident.Name == "" {
		ident.Name = account
	}
	if ident.Email == "" && account != "" && accountID != 0 {
		ident.Email = fmt.Sprintf("%d+%s@users.noreply.github.com", accountID, account)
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
		gitconfig.WriteString("[credential \"https://github.com\"]\n\thelper = \n\thelper = /usr/local/bin/ent-agent git-credential\n\tuseHttpPath = true\n")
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

const appsMCPServer = "apps"

func toolMCPServers(rec store.SandboxRecord) map[string]any {
	servers := map[string]any{}
	for tool, server := range map[string]map[string]any{
		api.ToolBrowser:  stdioMCP("/usr/local/bin/ent-agent", "browser-mcp"),
		api.ToolDevTools: stdioMCP("/usr/local/bin/ent-agent", "devtools-mcp"),
		api.ToolDesktop:  stdioMCP("/usr/local/bin/ent-agent", "desktop-mcp"),
	} {
		if rec.ToolEnabled(tool) {
			servers[tool] = server
		} else {
			servers[tool] = nil
		}
	}
	return servers
}

var toolPackages = []struct {
	tool, command, pkg string
	redactFiles        []string
}{
	{api.ToolBrowser, "agent-browser", "agent-browser@latest", nil},
	{api.ToolBrowser, "playwright-cli", "@playwright/cli@latest", []string{".playwright-cli"}},
	{api.ToolDevTools, "chrome-devtools-mcp", "chrome-devtools-mcp@latest", nil},
	{api.ToolAndroid, "agent-device", "agent-device@latest", nil},
}

func browserCLIShims() []agentproto.File {
	var files []agentproto.File
	for _, p := range toolPackages {
		if p.tool == api.ToolBrowser {
			files = append(files, agentproto.File{Path: "/usr/local/bin/" + p.command, Mode: 0o755, Content: []byte(secretredact.Shim(p.command, p.redactFiles...))})
		}
	}
	return files
}

func missingToolsCommand(rec store.SandboxRecord) string {
	var checks []string
	for _, p := range toolPackages {
		if rec.ToolEnabled(p.tool) {
			checks = append(checks, fmt.Sprintf("[ -x \"$(npm prefix -g)/bin/%s\" ] || npm install -g %s", p.command, p.pkg))
		}
	}
	if len(checks) == 0 {
		return ""
	}
	return "command -v npm >/dev/null && { " + strings.Join(checks, "; ") + "; } || true"
}

func stdioMCP(command string, args ...string) map[string]any {
	if args == nil {
		args = []string{}
	}
	return map[string]any{"type": "stdio", "command": command, "args": args}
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

func (s *Server) reconfigureNode(nodeID string) {
	recs, err := s.store.ListSandboxes(context.Background(), nodeID)
	if err != nil {
		return
	}
	s.reconfigureRunning(recs)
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
	s.reconfigureRunning(recs)
}

func (s *Server) reconfigureRunning(recs []store.SandboxRecord) {
	for _, rec := range recs {
		if rec.State == api.SandboxRunning {
			go func(rec store.SandboxRecord) {
				if err := s.configure(context.Background(), rec); err != nil {
					s.log.Warn("reconfigure failed", "sandbox", rec.Name, "err", err)
				}
			}(rec)
		}
	}
}

var chromePolicyDirs = []string{"/etc/opt/chrome/policies/managed", "/etc/chromium/policies/managed"}

func chromePolicyFiles() []agentproto.File {
	policy, _ := json.Marshal(map[string]any{
		"PasswordManagerEnabled":       false,
		"PasswordLeakDetectionEnabled": false,
		"AutofillCreditCardEnabled":    false,
	})
	browser, _ := json.Marshal(map[string]any{
		"DefaultBrowserSettingEnabled": false,
		"MetricsReportingEnabled":      false,
		"PromotionalTabsEnabled":       false,
		"BrowserSignin":                1,
		"PasswordManagerEnabled":       false,
		"PasswordLeakDetectionEnabled": false,
	})
	var files []agentproto.File
	for _, dir := range chromePolicyDirs {
		files = append(files,
			agentproto.File{Path: dir + "/ent-logins.json", Mode: 0o644, Content: policy},
			agentproto.File{Path: dir + "/ent.json", Mode: 0o644, Content: browser},
		)
	}
	return files
}

const (
	anthropicAPIKeyVar           = "ANTHROPIC_API_KEY"
	claudeAPIKeyFingerprintChars = 20
)

func environmentAPIKeyAnswers(key string, accountConnected bool) map[string][]string {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	fingerprint := key[max(0, len(key)-claudeAPIKeyFingerprintChars):]
	if accountConnected {
		return map[string][]string{"approved": {}, "rejected": {fingerprint}}
	}
	return map[string][]string{"approved": {fingerprint}, "rejected": {}}
}
