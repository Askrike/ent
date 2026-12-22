package api

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	AppConnected   = "connected"
	AppNeedsReauth = "needs_reauth"

	AppRequestAsking    = "asking"
	AppRequestConnected = "connected"
	AppRequestDeclined  = "declined"
	AppRequestExpired   = "expired"
	AppRequestPaid      = "paid"
	AppRequestPay       = "pay"

	EventAppRequest = "app_request"
	EventApps       = "apps"
)

type App struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Category    string          `json:"category,omitempty"`
	Domain      string          `json:"domain,omitempty"`
	MCPURL      string          `json:"mcpUrl"`
	Source      string          `json:"source"`
	Auth        AppAuth         `json:"auth"`
	Enabled     bool            `json:"enabled"`
	Ready       bool            `json:"ready"`
	NeedsAdmin  string          `json:"needsAdmin,omitempty"`
	Connection  *AppConnection  `json:"connection,omitempty"`
	Connections []AppConnection `json:"connections,omitempty"`
	Warning     string          `json:"warning,omitempty"`
}

type AppAuth struct {
	Kind            string   `json:"kind"`
	Scopes          []string `json:"scopes,omitempty"`
	ClientID        string   `json:"clientId,omitempty"`
	HasClientSecret bool     `json:"hasClientSecret,omitempty"`
	SetupURL        string   `json:"setupUrl,omitempty"`
	SetupHint       string   `json:"setupHint,omitempty"`
	NeedsClient     bool     `json:"needsClient,omitempty"`
	Header          string   `json:"header,omitempty"`
	Prefix          string   `json:"prefix,omitempty"`
	KeyURL          string   `json:"keyUrl,omitempty"`
	Shared          bool     `json:"shared,omitempty"`
	HasSharedKey    bool     `json:"hasSharedKey,omitempty"`
}

type AppConnection struct {
	Account     string    `json:"account,omitempty"`
	Identity    string    `json:"identity,omitempty"`
	Status      string    `json:"status"`
	Error       string    `json:"error,omitempty"`
	ConnectedAt time.Time `json:"connectedAt"`
	Tools       int       `json:"tools"`
}

type AppsList struct {
	Apps        []App    `json:"apps"`
	Admin       bool     `json:"admin"`
	RedirectURL string   `json:"redirectUrl"`
	FileErrors  []string `json:"fileErrors,omitempty"`
	AppsDir     string   `json:"appsDir,omitempty"`
}

type AppKeyRequest struct {
	Key       string `json:"key"`
	Account   string `json:"account,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}

type AppSettingsRequest struct {
	Enabled      *bool   `json:"enabled,omitempty"`
	ClientID     *string `json:"clientId,omitempty"`
	ClientSecret *string `json:"clientSecret,omitempty"`
	SharedKey    *string `json:"sharedKey,omitempty"`
}

type CustomAppRequest struct {
	ID           string   `json:"id,omitempty"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Domain       string   `json:"domain,omitempty"`
	MCPURL       string   `json:"mcpUrl"`
	AuthKind     string   `json:"authKind"`
	Scopes       []string `json:"scopes,omitempty"`
	ClientID     string   `json:"clientId,omitempty"`
	ClientSecret string   `json:"clientSecret,omitempty"`
	Header       string   `json:"header,omitempty"`
	Prefix       string   `json:"prefix,omitempty"`
	KeyURL       string   `json:"keyUrl,omitempty"`
	Shared       bool     `json:"shared,omitempty"`
	SharedKey    string   `json:"sharedKey,omitempty"`
	RequestID    string   `json:"requestId,omitempty"`
}

type AppRequest struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind,omitempty"`
	PayReason   string    `json:"payReason,omitempty"`
	SandboxID   string    `json:"sandboxId"`
	SandboxName string    `json:"sandboxName"`
	ClaudeID    string    `json:"claudeId,omitempty"`
	ToolUseID   string    `json:"toolUseId,omitempty"`
	AppID       string    `json:"appId"`
	AppName     string    `json:"appName"`
	Account     string    `json:"account,omitempty"`
	AppDomain   string    `json:"appDomain,omitempty"`
	AuthKind    string    `json:"authKind"`
	Reason      string    `json:"reason,omitempty"`
	State       string    `json:"state"`
	ConnectURL  string    `json:"connectUrl"`
	Error       string    `json:"error,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type AppConnectCreate struct {
	App       string `json:"app"`
	Account   string `json:"account,omitempty"`
	Reason    string `json:"reason,omitempty"`
	ToolUseID string `json:"toolUseId,omitempty"`
	ClaudeID  string `json:"claudeId,omitempty"`
}

type AppConnectResult struct {
	Request *AppRequest `json:"request,omitempty"`
	Message string      `json:"message"`
	Done    bool        `json:"done"`
}

type AppTool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations json.RawMessage `json:"annotations,omitempty"`
}

type AppToolList struct {
	Version string    `json:"version"`
	Tools   []AppTool `json:"tools"`
	Apps    []string  `json:"apps,omitempty"`
	Errors  []string  `json:"errors,omitempty"`
}

type AppToolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	ClaudeID  string          `json:"claudeId,omitempty"`
	ToolUseID string          `json:"toolUseId,omitempty"`
}

const AppAccountNameLimit = 16

var appAccountPattern = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

var ErrAppAccountName = errors.New("Name the account with up to 16 lowercase letters and digits, starting with a letter, such as work or personal.")

func AppAccountName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		return "", nil
	}
	if len(name) > AppAccountNameLimit || !appAccountPattern.MatchString(name) {
		return "", ErrAppAccountName
	}
	return name, nil
}

func AppToolPrefix(appID, account string) string {
	prefix := strings.ReplaceAll(appID, "-", "") + "_"
	if account != "" {
		prefix += account + "_"
	}
	return prefix
}
