package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	claudeAPIURL          = "https://api.anthropic.com"
	claudeOAuthBeta       = "oauth-2025-04-20"
	claudeUsageFreshFor   = 2 * time.Minute
	claudeUsageMinRefresh = 10 * time.Second
	claudeProbeSystem     = "You are Claude Code, Anthropic's official CLI for Claude."
)

var claudeProbeModels = []string{"claude-haiku-5-5", "claude-haiku-4-5", "claude-sonnet-5-5"}

var claudeUsageLabels = map[string]string{
	"five_hour":            "Current session (5h)",
	"5h":                   "Current session (5h)",
	"seven_day":            "Weekly, all models",
	"7d":                   "Weekly, all models",
	"seven_day_opus":       "Weekly, Opus",
	"7d_opus":              "Weekly, Opus",
	"seven_day_sonnet":     "Weekly, Sonnet",
	"7d_sonnet":            "Weekly, Sonnet",
	"seven_day_oauth_apps": "Weekly, connected apps",
}

var claudeUsageOrder = []string{"five_hour", "5h", "seven_day", "7d", "seven_day_sonnet", "7d_sonnet", "seven_day_opus", "7d_opus"}

func claudeAPIBase() string {
	if v := os.Getenv("ENT_CLAUDE_API_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return claudeAPIURL
}

type cachedClaudeUsage struct {
	tokenHint string
	usage     api.ClaudeUsage
}

type claudeUsageCache struct {
	mu      sync.Mutex
	entries map[string]cachedClaudeUsage
	fetch   func(ctx context.Context, token string) api.ClaudeUsage
}

func (c *claudeUsageCache) get(ctx context.Context, account claudeSecret, refresh bool) api.ClaudeUsage {
	hint := tokenHint(account.Token)
	c.mu.Lock()
	cached, ok := c.entries[account.ID]
	c.mu.Unlock()
	if ok && cached.tokenHint == hint {
		age := time.Since(cached.usage.CheckedAt)
		if age < claudeUsageMinRefresh || (!refresh && age < claudeUsageFreshFor) {
			return cached.usage
		}
	}
	fetch := c.fetch
	if fetch == nil {
		fetch = fetchClaudeUsage
	}
	usage := fetch(ctx, account.Token)
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]cachedClaudeUsage{}
	}
	c.entries[account.ID] = cachedClaudeUsage{tokenHint: hint, usage: usage}
	c.mu.Unlock()
	return usage
}

func (c *claudeUsageCache) forget(id string) {
	c.mu.Lock()
	delete(c.entries, id)
	c.mu.Unlock()
}

func fetchClaudeUsage(ctx context.Context, token string) api.ClaudeUsage {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	usage := api.ClaudeUsage{CheckedAt: time.Now().UTC()}
	windows, status, err := claudeUsageFromEndpoint(ctx, token)
	if err == nil && len(windows) > 0 {
		usage.Windows, usage.Status = windows, status
		return usage
	}
	if status == "unauthorized" {
		usage.Status, usage.Error = status, claudeSignedOutMessage
		return usage
	}
	windows, status, err = claudeUsageFromProbe(ctx, token)
	usage.Windows, usage.Status = windows, status
	if err != nil {
		usage.Error = err.Error()
	}
	return usage
}

type claudeUsageEntry struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    *string  `json:"resets_at"`
}

func claudeUsageFromEndpoint(ctx context.Context, token string) ([]api.ClaudeUsageWindow, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, claudeAPIBase()+"/api/oauth/usage", nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", claudeOAuthBeta)
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, "unauthorized", fmt.Errorf("usage endpoint: %s", resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("usage endpoint: %s", resp.Status)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, "", err
	}
	var windows []api.ClaudeUsageWindow
	for name, value := range body {
		if !strings.HasPrefix(name, "five_") && !strings.HasPrefix(name, "seven_") {
			continue
		}
		var entry claudeUsageEntry
		if json.Unmarshal(value, &entry) != nil || entry.Utilization == nil {
			continue
		}
		w := api.ClaudeUsageWindow{Name: name, Label: claudeUsageLabel(name), Utilization: *entry.Utilization}
		if entry.ResetsAt != nil {
			if t, err := time.Parse(time.RFC3339Nano, *entry.ResetsAt); err == nil {
				t = t.UTC()
				w.ResetsAt = &t
			}
		}
		windows = append(windows, w)
	}
	sortClaudeUsage(windows)
	return windows, claudeStatusFromWindows(windows), nil
}

func claudeUsageFromProbe(ctx context.Context, token string) ([]api.ClaudeUsageWindow, string, error) {
	var lastErr error
	for _, model := range claudeProbeModels {
		windows, status, code, err := claudeProbe(ctx, token, model)
		if len(windows) > 0 || status != "" {
			return windows, status, nil
		}
		if code == http.StatusUnauthorized || code == http.StatusForbidden {
			return nil, "unauthorized", errors.New(claudeSignedOutMessage)
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("Claude did not report usage for this account")
	}
	return nil, "", lastErr
}

func claudeProbe(ctx context.Context, token, model string) ([]api.ClaudeUsageWindow, string, int, error) {
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"max_tokens": 1,
		"system":     claudeProbeSystem,
		"messages":   []map[string]string{{"role": "user", "content": "."}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claudeAPIBase()+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", claudeOAuthBeta)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, "", 0, fmt.Errorf("could not reach Claude: %w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	windows, status := claudeUsageFromHeaders(resp.Header)
	if len(windows) == 0 && status == "" {
		return nil, "", resp.StatusCode, fmt.Errorf("Claude answered %s without usage information", resp.Status)
	}
	return windows, status, resp.StatusCode, nil
}

func claudeUsageFromHeaders(h http.Header) ([]api.ClaudeUsageWindow, string) {
	const prefix = "anthropic-ratelimit-unified-"
	claims := map[string]*api.ClaudeUsageWindow{}
	claim := func(name string) *api.ClaudeUsageWindow {
		if w, ok := claims[name]; ok {
			return w
		}
		w := &api.ClaudeUsageWindow{Name: name, Label: claudeUsageLabel(name), Utilization: -1}
		claims[name] = w
		return w
	}
	status := ""
	for key, values := range h {
		lower := strings.ToLower(key)
		if !strings.HasPrefix(lower, prefix) || len(values) == 0 {
			continue
		}
		rest := strings.TrimPrefix(lower, prefix)
		value := strings.TrimSpace(values[0])
		switch {
		case rest == "status":
			status = value
		case strings.HasSuffix(rest, "-utilization"):
			if f, err := strconv.ParseFloat(value, 64); err == nil {
				claim(strings.TrimSuffix(rest, "-utilization")).Utilization = f * 100
			}
		case strings.HasSuffix(rest, "-reset"):
			if secs, err := strconv.ParseInt(value, 10, 64); err == nil {
				t := time.Unix(secs, 0).UTC()
				claim(strings.TrimSuffix(rest, "-reset")).ResetsAt = &t
			}
		}
	}
	var windows []api.ClaudeUsageWindow
	for _, w := range claims {
		if w.Utilization >= 0 {
			windows = append(windows, *w)
		}
	}
	sortClaudeUsage(windows)
	return windows, status
}

func claudeUsageLabel(name string) string {
	if label, ok := claudeUsageLabels[name]; ok {
		return label
	}
	return strings.ReplaceAll(name, "_", " ")
}

func sortClaudeUsage(windows []api.ClaudeUsageWindow) {
	rank := func(name string) int {
		for i, n := range claudeUsageOrder {
			if n == name {
				return i
			}
		}
		return len(claudeUsageOrder)
	}
	sort.SliceStable(windows, func(i, j int) bool {
		ri, rj := rank(windows[i].Name), rank(windows[j].Name)
		if ri != rj {
			return ri < rj
		}
		return windows[i].Name < windows[j].Name
	})
}

func claudeStatusFromWindows(windows []api.ClaudeUsageWindow) string {
	status := "allowed"
	for _, w := range windows {
		if w.Utilization >= 100 {
			return "rejected"
		}
		if w.Utilization >= 80 {
			status = "allowed_warning"
		}
	}
	return status
}

const claudeSignedOutMessage = "Claude no longer accepts this sign-in. Press Add another account and sign in to it again, then remove this one."
