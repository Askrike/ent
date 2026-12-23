package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type Config struct {
	Addr              string
	DataDir           string
	BaseURL           string
	PreviewDomain     string
	WebUpstream       string
	WebDir            string
	UpdateChannel     string
	UpdatePublicKey   string
	UpdateFrom        string
	DistDir           string
	AdminGitHub       string
	AutoTLS           bool
	ACMEEmail         string
	ACMEAddr          string
	TrustedProxies    []string
	WebhooksPerMinute int
	SecretKeyFile     string
	SandboxBlockPorts string
	TCPPorts          []int
	TCPHost           string
	AutoStopDefault   time.Duration
	StoppedRetention  time.Duration
	Signup            string
	DefaultQuota      api.Quota
	DefaultSize       string
	Sizes             api.SizeList
	NoCustomSizes     bool
	Extensions        []extend.Extension
	Abuse             AbuseThresholds
}

const internalAddr = "127.0.0.1:44201"

const unknownOwner = "unknown owner"

type Server struct {
	started         time.Time
	certificates    atomic.Pointer[autocert.Manager]
	sandboxOwners   sync.Map
	typing          typingClaims
	memberStreams   memberStreams
	diskCopies      sync.Map
	backups         sync.Map
	quotaLocks      sync.Map
	seen            sync.Map
	abuse           abuseWatch
	modelSwitches   sync.Map
	restarting      sync.Map
	previewConns    previewConns
	tcpConns        previewConns
	tcp             tcpListeners
	newCertificates certificateBudget
	slashCommands   commandCache
	sessionCache    *listingCache[api.ClaudeSession]
	cfg             Config
	store           *store.Store
	hub             *Hub
	events          *Broker
	secret          []byte
	log             *slog.Logger
	base            *url.URL
	web             http.Handler

	claudeLogins    claudeLogins
	claudeMu        sync.Mutex
	claudeUsage     claudeUsageCache
	loginLinks      loginLinks
	push            pushWatch
	live            liveReads
	agentUpdates    agentUpdates
	jobs            *jobRunner
	clock           *routineClock
	downloadSums    fileSums
	logins          loginRequests
	apps            appsState
	secrets         secretRequests
	deliverHook     func(api.DeliverRequest) (api.DeliverResult, error)
	slack           slackState
	loginsMu        sync.Mutex
	ephemeralLogins sync.Map
	trustedProxies  []netip.Prefix
	networkPolicy   api.NetworkPolicy
	gates           gates
	manifestStates  manifestStates
	activity        activityTracker
	userAutoStops   sync.Map
	retentionSince  time.Time
	ext             extensions
	toolMCP         remoteMCP
	externalMu      sync.Mutex
}

func New(cfg Config) (*Server, error) {
	if cfg.BaseURL == "" {
		return nil, errors.New("base URL is required (e.g. https://ent.example.com)")
	}
	base, err := url.Parse(strings.TrimRight(cfg.BaseURL, "/"))
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("invalid base URL %q", cfg.BaseURL)
	}
	cfg.BaseURL = base.String()
	if cfg.PreviewDomain == "" {
		cfg.PreviewDomain = base.Hostname()
	}
	trusted, err := parseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, fmt.Errorf("trusted proxies: %w", err)
	}
	networkPolicy, err := parseNetworkPolicy(cfg.SandboxBlockPorts)
	if err != nil {
		return nil, fmt.Errorf("sandbox block ports: %w", err)
	}
	if err := cfg.Abuse.validate(); err != nil {
		return nil, err
	}
	if cfg.Signup, err = signupMode(cfg.Signup); err != nil {
		return nil, err
	}
	if len(cfg.Sizes) == 0 {
		cfg.Sizes = api.SizeList(api.Sizes)
	}
	for _, size := range cfg.Sizes {
		if problem := sizeProblem(size); problem != "" {
			return nil, fmt.Errorf("size %s: %s", size.Name, problem)
		}
	}
	if cfg.DefaultSize == "" {
		cfg.DefaultSize = api.DefaultSize
		if _, ok := cfg.Sizes.ByName(cfg.DefaultSize); !ok {
			cfg.DefaultSize = cfg.Sizes[0].Name
		}
	}
	if _, ok := cfg.Sizes.ByName(cfg.DefaultSize); !ok {
		return nil, fmt.Errorf("default size %q: choose %s", cfg.DefaultSize, cfg.Sizes.Choices())
	}
	if err := validQuota(cfg.DefaultQuota); err != nil {
		return nil, fmt.Errorf("default quota: %w", err)
	}
	ext, err := loadExtensions(cfg.Extensions)
	if err != nil {
		return nil, err
	}
	st, err := store.OpenWithSecretKey(cfg.DataDir, cfg.SecretKeyFile)
	if err != nil {
		return nil, err
	}
	st.RecordUsage(true)
	if err := st.SetUsageExportFloor(context.Background(), ext.exportUsage); err != nil {
		return nil, fmt.Errorf("usage export: %w", err)
	}
	if err := st.MoveAccountToolsToSandboxes(context.Background()); err != nil {
		return nil, fmt.Errorf("move account tools to sandboxes: %w", err)
	}
	s := &Server{
		started: time.Now(),
		cfg:     cfg,
		store:   st,
		events:  NewBroker(),
		log:     slog.Default(),
		base:    base,

		trustedProxies: trusted,
		networkPolicy:  networkPolicy,
		gates:          newGates(webhookRate(cfg.WebhooksPerMinute)),
		ext:            ext,
	}
	s.hub = NewHub(s)
	s.jobs = newJobRunner(st)
	s.clock = newRoutineClock()
	s.registerRoutineJobs()
	s.jobs.onError = func(kind, key string, attempts int, err error) {
		s.log.Warn("job failed", "kind", kind, "key", key, "attempts", attempts, "err", err)
	}
	s.sessionCache = newListingCache(s.sandboxSessions, sessionListingPolicy)
	s.sessionCache.changed = s.sessionListingChanged
	s.sessionCache.loaded = s.rememberSessionTitles
	ctx := context.Background()
	if s.secret, err = loadSecret(ctx, st); err != nil {
		return nil, err
	}
	if err := st.FailInterruptedSetups(ctx, "the ent server restarted while the setup command was running"); err != nil {
		return nil, err
	}
	if err := s.resealLogins(ctx); err != nil {
		return nil, err
	}
	s.warnAboutKeyInDataDir()
	if err := s.loadLoginRequests(ctx); err != nil {
		return nil, fmt.Errorf("login requests: %w", err)
	}
	if err := s.turnBuiltinAppsOffOnFreshInstall(ctx); err != nil {
		return nil, fmt.Errorf("apps: %w", err)
	}
	if err := s.ensureAdmin(ctx); err != nil {
		return nil, fmt.Errorf("users: %w", err)
	}
	s.web = s.webHandler()
	s.announceSetupLink(ctx)
	for _, e := range cfg.Extensions {
		if err := e.Attach(extensionHost{s}); err != nil {
			st.Close()
			return nil, fmt.Errorf("extension %s: %w", e.Name(), err)
		}
	}
	return s, nil
}

func (s *Server) warnAboutKeyInDataDir() {
	if s.cfg.SecretKeyFile == "" {
		return
	}
	leftover := filepath.Join(s.cfg.DataDir, store.DataDirKeyFile)
	if _, err := os.Stat(leftover); err == nil {
		s.log.Warn("secrets are encrypted with the key in ENT_SECRET_KEY_FILE, but the data directory still holds the old key; delete it so a copy of the data directory cannot decrypt anything it held before", "file", leftover)
	}
}

func loadSecret(ctx context.Context, st *store.Store) ([]byte, error) {
	secret, err := st.Setting(ctx, "secret")
	if err != nil {
		return nil, err
	}
	if secret == "" {
		secret = randomHex(32)
		if err := st.SetSetting(ctx, "secret", secret); err != nil {
			return nil, err
		}
	}
	return hex.DecodeString(secret)
}

func (s *Server) Close() error {
	s.closeRemotes()
	return s.store.Close()
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)
	return s.withPreview(s.withSecurityHeaders(compressAPI(limitPublicBodies(mux))))
}

func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/status", s.handleStatus)
	mux.HandleFunc("GET /auth/github", s.handleGitHubSignIn)
	mux.HandleFunc("GET /auth/github/callback", s.handleGitHubSignInCallback)
	mux.HandleFunc("POST /api/v1/auth/login", s.limited(s.gates.login, s.handleLogin))
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/v1/auth/device", s.limited(s.gates.device, s.handleDeviceStart))
	mux.HandleFunc("POST /api/v1/auth/device/poll", s.limited(s.gates.poll, s.handleDevicePoll))
	mux.HandleFunc("GET /api/v1/auth/device/info", s.auth(s.handleDeviceInfo))
	mux.HandleFunc("POST /api/v1/auth/device/approve", s.auth(s.handleDeviceApprove))
	mux.HandleFunc("POST /api/v1/auth/sign-out-everywhere", s.auth(s.handleSignOutEverywhere))
	mux.HandleFunc("POST /api/v1/auth/login-link", s.sandboxAuth(s.handleCreateLoginLink))
	mux.HandleFunc("GET /auth/link", s.limited(s.gates.link, s.handleLoginLink))
	mux.HandleFunc("POST /auth/link", s.limited(s.gates.link, s.handleConfirmLoginLink))
	mux.HandleFunc("GET /api/v1/me", s.auth(s.handleMe))
	mux.HandleFunc("PUT /api/v1/me/timezone", s.auth(s.handleSetTimezone))
	mux.HandleFunc("GET /api/v1/users", s.adminAuth(s.handleListUsers))
	mux.HandleFunc("GET /api/v1/apps", s.auth(s.handleListApps))
	mux.HandleFunc("GET /api/v1/apps/callback", s.handleAppCallback)
	mux.HandleFunc("GET /api/v1/apps/requests", s.auth(s.handleListAppRequests))
	mux.HandleFunc("GET /api/v1/secret-requests", s.auth(s.handleListSecretRequests))
	mux.HandleFunc("POST /api/v1/secret-requests/{rid}", s.auth(s.handleAnswerSecretRequest))
	mux.HandleFunc("POST /api/v1/secret-requests/{rid}/decline", s.auth(s.handleDeclineSecretRequest))
	mux.HandleFunc("POST /api/v1/apps/requests/{rid}/decline", s.auth(s.handleDeclineAppRequest))
	mux.HandleFunc("POST /api/v1/apps/requests/{rid}/paid", s.auth(s.handlePaidAppRequest))
	mux.HandleFunc("GET /api/v1/apps/{app}/authorize", s.browserAuth(s.handleAuthorizeApp))
	mux.HandleFunc("POST /api/v1/apps/{app}/key", s.auth(s.handleSetAppKey))
	mux.HandleFunc("DELETE /api/v1/apps/{app}/connection", s.auth(s.handleDeleteAppConnection))
	mux.HandleFunc("GET /api/v1/admin/apps", s.adminAuth(s.handleAdminListApps))
	mux.HandleFunc("POST /api/v1/admin/apps", s.adminAuth(s.handleAdminAddApp))
	mux.HandleFunc("PUT /api/v1/admin/apps/{app}", s.adminAuth(s.handleAdminSetApp))
	mux.HandleFunc("DELETE /api/v1/admin/apps/{app}", s.adminAuth(s.handleAdminDeleteApp))
	mux.HandleFunc("GET /api/v1/slack", s.auth(s.handleSlackStatus))
	mux.HandleFunc("GET /api/v1/slack/install", s.browserAuth(s.handleSlackInstall))
	mux.HandleFunc("GET /api/v1/slack/link", s.browserAuth(s.handleSlackLinkStart))
	mux.HandleFunc("GET /api/v1/slack/oauth/callback", s.handleSlackCallback)
	mux.HandleFunc("PUT /api/v1/slack/links/{team}/{user}", s.auth(s.handleUpdateSlackLink))
	mux.HandleFunc("DELETE /api/v1/slack/links/{team}/{user}", s.auth(s.handleDeleteSlackLink))
	mux.HandleFunc("POST /api/v1/admin/slack/app", s.adminAuth(s.handleAdminSlackApp))
	mux.HandleFunc("DELETE /api/v1/admin/slack/app", s.adminAuth(s.handleAdminDeleteSlackApp))
	mux.HandleFunc("POST /api/v1/admin/slack/installations", s.adminAuth(s.handleAdminAddSlackInstall))
	mux.HandleFunc("DELETE /api/v1/admin/slack/installations/{team}", s.adminAuth(s.handleAdminDeleteSlackInstall))
	mux.HandleFunc("POST /hooks/slack/events", s.handleSlackEvents)
	mux.HandleFunc("POST /hooks/slack/interactive", s.handleSlackInteractive)
	mux.HandleFunc("POST /api/v1/users", s.adminAuth(s.handleAddUser))
	mux.HandleFunc("PATCH /api/v1/users/{id}", s.adminAuth(s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", s.adminAuth(s.handleDeleteUser))
	mux.HandleFunc("GET /auth/github/connect", s.handleConnectGitHub)
	mux.HandleFunc("GET /auth/claude/{state}", s.handleClaudeLoginRedirect)

	mux.HandleFunc("GET /api/v1/tokens", s.auth(s.handleListTokens))
	mux.HandleFunc("POST /api/v1/tokens", s.auth(s.handleCreateToken))
	mux.HandleFunc("DELETE /api/v1/tokens/{id}", s.auth(s.handleDeleteToken))

	mux.HandleFunc("GET /api/v1/events", s.auth(s.handleEvents))
	mux.HandleFunc("GET /api/v1/push/key", s.auth(s.handlePushKey))
	mux.HandleFunc("POST /api/v1/push/subscriptions", s.auth(s.handleSavePushSubscription))
	mux.HandleFunc("DELETE /api/v1/push/subscriptions", s.auth(s.handleDeletePushSubscription))
	mux.HandleFunc("POST /api/v1/push/test", s.auth(s.handleTestPush))
	mux.HandleFunc("GET /api/v1/sizes", s.sandboxAuth(s.handleSizes))

	mux.HandleFunc("GET /api/v1/sandboxes", s.sandboxAuth(s.handleListSandboxes))
	mux.HandleFunc("POST /api/v1/sandboxes", s.sandboxAuth(s.handleCreateSandbox))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}", s.sandboxAuth(s.sharedWith(rightView, s.handleGetSandbox)))
	mux.HandleFunc("PATCH /api/v1/sandboxes/{id}", s.sandboxAuth(s.handleUpdateSandbox))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{id}", s.sandboxAuth(s.handleDeleteSandbox))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/start", s.sandboxAuth(s.sharedWith(rightUse, s.handleStartSandbox)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/stop", s.sandboxAuth(s.sharedWith(rightUse, s.handleStopSandbox)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/restart", s.sandboxAuth(s.sharedWith(rightUse, s.handleRestartSandbox)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/fork", s.sandboxAuth(s.handleForkSandbox))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/move", s.sandboxAuth(s.handleMoveSandbox))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/backup", s.sandboxAuth(s.handleBackupSandbox))
	mux.HandleFunc("POST /api/v1/sandboxes/restore", s.sandboxAuth(s.handleRestoreSandbox))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/exec", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleExec))))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/uploads", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleUpload))))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/uploads/{dir}/{name}", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleGetUpload))))
	mux.HandleFunc("GET /api/v1/sessions", s.sandboxAuth(s.handleListAllSessions))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/sessions", s.sandboxAuth(s.sharedWith(rightView, s.handleListSandboxSessions)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/commands", s.sandboxAuth(s.sharedWith(rightUse, s.handleSlashCommands)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleStartSession))))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/folders", s.sandboxAuth(s.sharedWith(rightUse, s.handleSessionFolders)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/sessions/{sid}/events", s.sandboxAuth(s.sharedWith(rightView, s.handleSessionEvents)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/resume", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleResumeSession))))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/read", s.sandboxAuth(s.sharedWith(rightView, s.handleMarkSessionRead)))
	mux.HandleFunc("PUT /api/v1/sandboxes/{id}/sessions/{sid}/parent", s.sandboxAuth(s.sharedWith(rightUse, s.handleSetSessionParent)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/archive", s.sandboxAuth(s.sharedWith(rightUse, s.handleArchiveSession)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/restore", s.sandboxAuth(s.sharedWith(rightUse, s.handleRestoreSession)))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{id}/sessions/{sid}", s.sandboxAuth(s.handleDeleteSession))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/engine", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleSetSessionEngine))))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/keys", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleSessionKeys))))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/sessions/{sid}/prompt", s.sandboxAuth(s.sharedWith(rightView, s.handleSessionPrompt)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/model", s.sandboxAuth(s.sharedWith(rightUse, s.handleSessionModel)))
	mux.HandleFunc("PUT /api/v1/sandboxes/{id}/sessions/{sid}/subagent-model", s.sandboxAuth(s.sharedWith(rightUse, s.handleSetSessionSubagentModel)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/sessions/{sid}/images/{ref}", s.sandboxAuth(s.sharedWith(rightView, s.handleSessionImage)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/sessions/{sid}/share", s.auth(s.handleGetSessionShare))
	mux.HandleFunc("PUT /api/v1/sandboxes/{id}/sessions/{sid}/share", s.auth(s.handlePutSessionShare))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{id}/sessions/{sid}/share", s.auth(s.handleDeleteSessionShare))
	mux.HandleFunc("GET /api/v1/shared/{token}", s.handleSharedSession)
	mux.HandleFunc("GET /api/v1/shared/{token}/events", s.handleSharedSessionEvents)
	mux.HandleFunc("GET /api/v1/shared/{token}/images/{ref}", s.handleSharedSessionImage)
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/connect", s.sandboxAuth(s.sharedWith(rightUse, s.handleConnect)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/terminal", s.sandboxAuth(s.sharedWith(rightUse, s.handleTerminal)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/terminal/text", s.sandboxAuth(s.sharedWith(rightUse, s.handleTerminalText)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/vnc", s.sandboxAuth(s.sharedWith(rightView, s.handleVNC)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/stats", s.sandboxAuth(s.sharedWith(rightView, s.handleSandboxStats)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/listening", s.sandboxAuth(s.sharedWith(rightView, s.handleListeningPorts)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/memories", s.sandboxAuth(s.sharedWith(rightUse, s.handleListMemories)))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{id}/memories", s.sandboxAuth(s.handleDeleteMemory))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/ports", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleHostPort))))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{id}/ports/{port}", s.sandboxAuth(s.sharedWith(rightUse, s.handleUnhostPort)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/ports/{port}/url", s.sandboxAuth(s.sharedWith(rightUse, s.handlePortURL)))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/ports/{port}/open", s.sandboxAuth(s.sharedWith(rightUse, s.handleOpenPort)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/provision", s.sandboxAuth(s.handleReprovision))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/members", s.auth(s.handleListSandboxMembers))
	mux.HandleFunc("PUT /api/v1/sandboxes/{id}/members", s.auth(s.handleShareSandbox))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{id}/members/{user}", s.auth(s.handleUnshareSandbox))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{id}/membership", s.auth(s.handleLeaveSandbox))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/login-requests", s.auth(s.handleListLoginRequests))
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/login-requests/{rid}", s.auth(s.handleGetLoginRequest))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/login-requests/{rid}/answer", s.auth(s.handleAnswerLoginRequest))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/login-requests/{rid}/cookies", s.auth(s.handleImportCookies))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/terminals", s.auth(s.sharedWith(rightUse, s.handleTerminalPresence)))
	mux.HandleFunc("GET /api/v1/login-requests/{rid}", s.auth(s.handleFindLoginRequest))
	mux.HandleFunc("GET /api/v1/logins", s.auth(s.handleListLogins))
	mux.HandleFunc("POST /api/v1/logins", s.auth(s.handleCreateLogin))
	mux.HandleFunc("PATCH /api/v1/logins/{lid}", s.auth(s.handleUpdateLogin))
	mux.HandleFunc("DELETE /api/v1/logins/{lid}", s.auth(s.handleDeleteLogin))
	mux.HandleFunc("PUT /api/v1/logins/{lid}/sandboxes/{sid}", s.auth(s.handleGrantLoginSandbox))
	mux.HandleFunc("DELETE /api/v1/logins/{lid}/sandboxes/{sid}", s.auth(s.handleRevokeLoginSandbox))
	mux.HandleFunc("POST /api/v1/logins/{lid}/reveal", s.auth(s.handleRevealLogin))

	mux.HandleFunc("GET /api/v1/nodes", s.sandboxAuth(s.handleListNodes))
	mux.HandleFunc("GET /api/v1/nodes/{id}", s.adminAuth(s.handleGetNode))
	mux.HandleFunc("PATCH /api/v1/nodes/{id}", s.adminAuth(s.handleUpdateNode))
	mux.HandleFunc("DELETE /api/v1/nodes/{id}", s.adminAuth(s.handleDeleteNode))
	mux.HandleFunc("POST /api/v1/nodes/{id}/image/rebuild", s.adminAuth(s.handleRebuildImage))
	mux.HandleFunc("GET /api/v1/join-tokens", s.adminAuth(s.handleListJoinTokens))
	mux.HandleFunc("POST /api/v1/join-tokens", s.adminAuth(s.handleCreateJoinToken))
	mux.HandleFunc("DELETE /api/v1/join-tokens/{id}", s.adminAuth(s.handleDeleteJoinToken))

	mux.HandleFunc("GET /api/v1/integrations", s.auth(s.handleIntegrations))
	mux.HandleFunc("PUT /api/v1/integrations/claude", s.auth(s.handleSetClaude))
	mux.HandleFunc("DELETE /api/v1/integrations/claude", s.auth(s.handleDeleteClaude))
	mux.HandleFunc("POST /api/v1/integrations/claude/login", s.auth(s.handleClaudeLoginStart))
	mux.HandleFunc("GET /api/v1/integrations/claude/accounts", s.auth(s.handleListClaudeAccounts))
	mux.HandleFunc("PATCH /api/v1/integrations/claude/accounts/{id}", s.auth(s.handleUpdateClaudeAccount))
	mux.HandleFunc("DELETE /api/v1/integrations/claude/accounts/{id}", s.auth(s.handleDeleteClaudeAccount))
	mux.HandleFunc("POST /api/v1/integrations/claude/accounts/{id}/activate", s.auth(s.handleActivateClaudeAccount))
	mux.HandleFunc("PUT /api/v1/integrations/claude/auto-switch", s.auth(s.handleSetClaudeAutoSwitch))
	mux.HandleFunc("PUT /api/v1/integrations/session-model", s.auth(s.handleSetSessionModel))
	mux.HandleFunc("PUT /api/v1/integrations/sandbox-access", s.auth(s.handleSetSandboxAccess))
	mux.HandleFunc("PUT /api/v1/integrations/ai-search", s.auth(s.handleSetAISearch))
	mux.HandleFunc("PUT /api/v1/integrations/auto-stop", s.auth(s.handleSetAutoStop))
	mux.HandleFunc("POST /api/v1/sessions/search", s.auth(s.handleSearchSessions))
	mux.HandleFunc("POST /api/v1/integrations/claude/login/complete", s.auth(s.handleClaudeLoginComplete))
	mux.HandleFunc("PUT /api/v1/integrations/git", s.auth(s.handleSetGit))
	mux.HandleFunc("POST /api/v1/integrations/github/manifest", s.setupOrAdmin(s.handleGitHubManifest))
	mux.HandleFunc("GET /api/v1/integrations/github/callback", s.handleGitHubCallback)
	mux.HandleFunc("GET /api/v1/integrations/github/setup", s.handleGitHubSetup)
	mux.HandleFunc("POST /api/v1/integrations/github/webhook", s.handleGitHubWebhook)
	mux.HandleFunc("POST /api/v1/integrations/github/sync", s.auth(s.handleGitHubSync))
	mux.HandleFunc("DELETE /api/v1/integrations/github", s.adminAuth(s.handleDeleteGitHub))
	mux.HandleFunc("PUT /api/v1/integrations/github/token", s.auth(s.handleSetGitHubToken))
	mux.HandleFunc("DELETE /api/v1/integrations/github/token", s.auth(s.handleDeleteGitHubToken))
	mux.HandleFunc("GET /api/v1/github/repos", s.auth(s.handleGitHubRepos))

	mux.HandleFunc("GET /api/v1/env", s.auth(s.handleListEnv))
	mux.HandleFunc("PUT /api/v1/env", s.auth(s.handleSetEnv))
	mux.HandleFunc("DELETE /api/v1/env/{key}", s.auth(s.handleDeleteEnv))

	mux.HandleFunc("POST /api/v1/workers/register", s.limited(s.gates.register, s.handleRegister))
	mux.HandleFunc("GET /api/v1/workers/connect", s.handleWorkerConnect)
	mux.HandleFunc("GET /api/v1/meta/github-token", s.meta(s.handleMetaGitHubToken))
	mux.HandleFunc("GET /api/v1/meta/github-user-token", s.meta(s.handleMetaGitHubUserToken))
	mux.HandleFunc("GET /api/v1/meta/self", s.meta(s.handleMetaSelf))
	mux.HandleFunc("POST /api/v1/meta/ports", s.meta(s.handleMetaHostPort))
	mux.HandleFunc("DELETE /api/v1/meta/ports/{port}", s.meta(s.handleMetaUnhostPort))
	mux.HandleFunc("POST /api/v1/meta/files", s.meta(s.handleMetaFileLink))
	mux.HandleFunc("POST /api/v1/meta/login-requests", s.meta(s.handleMetaCreateLoginRequest))
	mux.HandleFunc("GET /api/v1/meta/login-requests/{rid}", s.meta(s.handleMetaWaitLoginRequest))
	mux.HandleFunc("POST /api/v1/meta/login-requests/{rid}", s.meta(s.handleMetaLoginProgress))
	mux.HandleFunc("GET /api/v1/meta/logins", s.meta(s.handleMetaListLogins))
	mux.HandleFunc("GET /api/v1/meta/apps/tools", s.meta(s.handleMetaAppTools))
	mux.HandleFunc("POST /api/v1/meta/apps/call", s.meta(s.handleMetaCallAppTool))
	mux.HandleFunc("POST /api/v1/meta/apps/requests", s.meta(s.handleMetaCreateAppRequest))
	mux.HandleFunc("GET /api/v1/meta/apps/requests/{rid}", s.meta(s.handleMetaWaitAppRequest))
	mux.HandleFunc("POST /api/v1/meta/secret-requests", s.meta(s.handleMetaCreateSecretRequest))
	mux.HandleFunc("GET /api/v1/meta/secret-requests/{rid}", s.meta(s.handleMetaWaitSecretRequest))
	mux.HandleFunc("POST /api/v1/meta/secret-requests/{rid}", s.meta(s.handleMetaEndSecretRequest))
	mux.HandleFunc("POST /api/v1/meta/logins", s.meta(s.handleMetaSaveLogin))
	mux.HandleFunc("POST /api/v1/meta/logins/generate", s.meta(s.handleMetaGenerateLogin))
	mux.HandleFunc("GET /api/v1/meta/logins/{lid}/{field}", s.meta(s.handleMetaLoginSecret))
	mux.HandleFunc("GET /api/v1/files/{token}", s.handleFileLinkInfo)
	mux.HandleFunc("GET /files/{token}/{name}", s.handleFileLinkDownload)

	mux.HandleFunc("GET /install.sh", s.handleInstallWorker)
	mux.HandleFunc("GET /install-cli.sh", s.handleInstallCLI)
	mux.HandleFunc("GET /install-cli.ps1", s.handleInstallCLIPowerShell)
	mux.HandleFunc("GET /download/{name}", s.handleDownload)
	mux.HandleFunc("GET /api/v1/tls/ask", s.handleTLSAsk)
	mux.HandleFunc("/x/", s.handleExtensionRoute)
	mux.HandleFunc("/mcp", s.sandboxAuth(s.handleMCP))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.handleProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleAuthorizationServerMetadata)
	mux.HandleFunc("POST /oauth/register", s.limited(s.gates.oauth, s.handleRegisterOAuthClient))
	mux.HandleFunc("GET /oauth/authorize", s.limited(s.gates.oauth, s.handleOAuthAuthorize))
	mux.HandleFunc("POST /oauth/authorize", s.limited(s.gates.oauth, s.handleOAuthConsent))
	mux.HandleFunc("POST /oauth/token", s.limited(s.gates.oauth, s.handleOAuthToken))
	mux.HandleFunc("POST /oauth/revoke", s.limited(s.gates.oauth, s.handleOAuthRevoke))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	s.routineRoutes(mux)
	s.adminRoutes(mux)
	s.pageRoutes(mux)
	s.templateRoutes(mux)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/", s.web)
}

func (s *Server) Run(ctx context.Context) error {
	s.recoverMoves(ctx)
	if err := s.initRetention(ctx); err != nil {
		return err
	}
	go s.scanSandboxesLoop(ctx)
	go s.watchSessionsLoop(ctx)
	go s.keepListingsWarmLoop(ctx)
	go s.agentUpdateLoop(ctx)
	go s.jobs.loop(ctx)
	go s.runClock(ctx)
	go s.setUpGitHubEvents(ctx)
	go s.updateCheckLoop(ctx)
	go s.abuseLoop(ctx)
	go s.claudeAutoSwitchLoop(ctx)
	go s.checkpointUsageLoop(ctx)
	s.listenTCPPorts(ctx)
	srv := &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 20 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	if s.cfg.AutoTLS {
		internal := &http.Server{Addr: internalAddr, Handler: srv.Handler, ReadHeaderTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute}
		go func() {
			if err := internal.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.log.Error("internal listener failed", "addr", internalAddr, "err", err)
			}
		}()
		go func() {
			<-ctx.Done()
			internal.Close()
		}()
		return s.runTLS(ctx, srv)
	}
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	s.log.Info("ent server listening", "addr", ln.Addr().String(), "url", s.cfg.BaseURL)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	status := api.Status{
		Version:       versionString(),
		SetupRequired: s.setupRequired(ctx),
		PasswordLogin: s.passwordSet(ctx),
		BaseURL:       s.cfg.BaseURL,
		PreviewDomain: s.cfg.PreviewDomain,
		Signup:        s.signupStatus(ctx),
		FixedSizes:    s.cfg.NoCustomSizes,
		TCPHost:       s.tcpHost(),
	}
	status.SignInNote, status.SignInLinks = s.signInNote(status.Signup == signupOpen)
	status.PublicPages = s.publicPageRefs()
	if p, ok := s.authenticate(r); ok {
		status.Authenticated = true
		user := s.userView(ctx, p.user)
		status.User = &user
		if p.user.ID != "" && !p.scoped() {
			status.SettingsLinks = s.settingsLinks(ctx, p.user)
			status.Pages = s.pageRefs(p.admin())
		}
		if p.admin() && !p.scoped() {
			status.UpdatesNeeded = s.updatesNeeded(ctx)
		}
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) setupOrAdmin(next http.HandlerFunc) http.HandlerFunc {
	admin := s.adminAuth(next)
	return func(w http.ResponseWriter, r *http.Request) {
		if s.setupRequired(r.Context()) {
			next(w, r)
			return
		}
		admin(w, r)
	}
}

func (s *Server) handleSizes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pricedSizes())
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeRevalidatedJSON(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	body = append(body, '\n')
	sum := sha256.Sum256(body)
	etag := `W/"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(body)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, api.Error{Error: msg})
}

type statusError struct {
	code  int
	msg   string
	plain string
}

func (e statusError) Error() string { return e.msg }

func failWith(code int, msg string) error {
	return statusError{code: code, msg: msg}
}

func noRoomFailure(msg, plain string) error {
	return statusError{code: http.StatusServiceUnavailable, msg: msg, plain: plain}
}

func forCaller(ctx context.Context, err error) error {
	var se statusError
	if principalFrom(ctx).admin() || !errors.As(err, &se) || se.plain == "" {
		return err
	}
	return statusError{code: se.code, msg: se.plain}
}

func (s *Server) failureFor(ctx context.Context, userID, prefix string, err error) string {
	var se statusError
	if !errors.As(err, &se) || se.plain == "" {
		return prefix + err.Error()
	}
	if user, uerr := s.store.User(ctx, userID); uerr == nil && user.Admin {
		return prefix + err.Error()
	}
	return se.plain
}

func writeFailure(w http.ResponseWriter, err error) {
	var se statusError
	if errors.As(err, &se) {
		writeError(w, se.code, se.msg)
		return
	}
	writeQuotaOrError(w, err)
}

func readJSON(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 8<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

const idAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"

func randomID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = idAlphabet[int(b[i])%len(idAlphabet)]
	}
	return string(b)
}
