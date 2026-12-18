package server

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/claudelive"
)

const (
	sandboxClaudeCredentials = "/etc/ent/claude-credentials.json"
	sandboxClaudeToken       = claudelive.ClaudeTokenFile
)

type claudeSyncPaths struct {
	Credentials string
	Token       string
	Applied     string
	Home        string
	Owner       string
}

var sandboxClaudeSync = claudeSyncPaths{
	Credentials: sandboxClaudeCredentials,
	Token:       sandboxClaudeToken,
	Applied:     "/etc/ent/claude-token.applied",
	Home:        "/home/user",
	Owner:       "user",
}

const claudeSyncTemplate = `src={credentials}
token={token}
applied={applied}
dir={home}/.claude
dst="$dir/.credentials.json"
if [ -s "$dst" ] && ! { [ -s "$applied" ] && grep -qF -f "$applied" "$dst"; }; then
  echo "Claude credentials: keeping the login made inside this sandbox"
elif [ -s "$src" ]; then
  if ! cmp -s "$src" "$dst"; then
    mkdir -p "$dir" && chown {owner}:{owner} "$dir"
    install -o {owner} -g {owner} -m 600 "$src" "$dst.ent" && mv -f "$dst.ent" "$dst"
  fi
  install -m 600 "$token" "$applied"
else
  rm -f "$dst" "$applied"
fi`

func (p claudeSyncPaths) script() string {
	return strings.NewReplacer(
		"{credentials}", shellQuote(p.Credentials),
		"{token}", shellQuote(p.Token),
		"{applied}", shellQuote(p.Applied),
		"{home}", shellQuote(p.Home),
		"{owner}", shellQuote(p.Owner),
	).Replace(claudeSyncTemplate)
}

type claudeCredentialFile struct {
	ClaudeAiOauth claudeCredentialOAuth `json:"claudeAiOauth"`
}

type claudeCredentialOAuth struct {
	AccessToken  string   `json:"accessToken"`
	RefreshToken *string  `json:"refreshToken"`
	ExpiresAt    int64    `json:"expiresAt"`
	Scopes       []string `json:"scopes"`
}

func claudeCredentialFiles(active claudeSecret) []agentproto.File {
	if active.Token == "" {
		return []agentproto.File{{Path: sandboxClaudeCredentials, Remove: true}, {Path: sandboxClaudeToken, Remove: true}}
	}
	expires := active.UpdatedAt.Add(claudeTokenLifetime)
	if active.ExpiresAt != nil {
		expires = *active.ExpiresAt
	}
	if active.UpdatedAt.IsZero() && active.ExpiresAt == nil {
		expires = time.Now().Add(claudeTokenLifetime)
	}
	content, _ := json.Marshal(claudeCredentialFile{ClaudeAiOauth: claudeCredentialOAuth{
		AccessToken: active.Token,
		ExpiresAt:   expires.UnixMilli(),
		Scopes:      []string{claudeScope},
	}})
	return []agentproto.File{
		{Path: sandboxClaudeCredentials, Mode: 0o600, Content: content},
		{Path: sandboxClaudeToken, Mode: 0o600, Content: []byte(active.Token)},
	}
}
