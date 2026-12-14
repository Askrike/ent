package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	aiSearchKey            = "ai_search"
	sessionSearchLimit     = 150
	sessionSearchMatches   = 8
	sessionSearchFieldLen  = 240
	sessionSearchQueryLen  = 300
	sessionSearchTimeout   = 20 * time.Second
	sessionSearchMaxTokens = 1024
)

var sessionSearchModels = []string{"claude-haiku-5-5", "claude-haiku-4-5"}

const sessionSearchInstructions = `You help a developer find one of their Claude Code sessions (threads) from a short search.
You get the search and a numbered list of sessions with their title, sandbox, working directory, first prompt, last prompt and last reply.
Return the sessions the search is about, judging by meaning and not only exact words: a synonym, a related term or the same feature, bug, project or tool counts. The title says most about a session; the prompts and replies help when the title is vague.
Return only sessions that clearly fit, best first. Usually that is one to three. Never add weak or unrelated sessions to fill the list; an empty list is a fine answer.
Answer with JSON only, no prose: {"matches":[numbers]} with at most 8 session numbers.`

var errNoSearchAccount = errors.New("connect a Claude account in Settings to search with Claude")

type aiSearchSetting struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) aiSearchEnabled(ctx context.Context, userID string) bool {
	var setting aiSearchSetting
	s.userSetting(ctx, userID, aiSearchKey, &setting)
	return setting.Enabled
}

func (s *Server) handleSetAISearch(w http.ResponseWriter, r *http.Request) {
	var req api.AISearchSettings
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.setUserSetting(r.Context(), currentUserID(r), aiSearchKey, aiSearchSetting{Enabled: req.Enabled}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleSearchSessions(w http.ResponseWriter, r *http.Request) {
	var req api.SessionSearchRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	userID := currentUserID(r)
	result := api.SessionSearchResult{Matches: []api.SessionSearchMatch{}}
	if !s.aiSearchEnabled(ctx, userID) {
		writeJSON(w, http.StatusOK, result)
		return
	}
	result.Enabled = true
	query := truncateRunes(strings.TrimSpace(req.Query), sessionSearchQueryLen)
	if query == "" {
		writeJSON(w, http.StatusOK, result)
		return
	}
	account, ok := s.activeClaude(ctx, userID)
	if !ok {
		result.Error = errNoSearchAccount.Error()
		writeJSON(w, http.StatusOK, result)
		return
	}
	sessions, err := fromRunningSandboxes(ctx, s, "search claude sessions", s.cachedSandboxSessions)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.annotateSessions(ctx, sessions)
	candidates := searchCandidates(sessions)
	if len(candidates) == 0 {
		writeJSON(w, http.StatusOK, result)
		return
	}
	picked, err := askClaudeForSessions(ctx, account.Token, query, candidates)
	if err != nil {
		s.log.Debug("search claude sessions", "err", err)
		result.Error = err.Error()
		writeJSON(w, http.StatusOK, result)
		return
	}
	for _, index := range picked {
		result.Matches = append(result.Matches, api.SessionSearchMatch{SandboxID: candidates[index].SandboxID, ID: candidates[index].ID})
	}
	writeJSON(w, http.StatusOK, result)
}

func searchCandidates(sessions []api.ClaudeSession) []api.ClaudeSession {
	var out []api.ClaudeSession
	for _, session := range sessions {
		if !session.Archived {
			out = append(out, session)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > sessionSearchLimit {
		out = out[:sessionSearchLimit]
	}
	return out
}

func sessionSearchPrompt(query string, sessions []api.ClaudeSession) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Search: %s\n\nSessions:\n", query)
	for i, session := range sessions {
		fmt.Fprintf(&b, "\n[%d] %s\n", i+1, oneLine(session.Title, sessionSearchFieldLen))
		sandbox := session.SandboxName
		if sandbox == "" {
			sandbox = session.SandboxID
		}
		fmt.Fprintf(&b, "sandbox: %s", sandbox)
		if session.Cwd != "" {
			fmt.Fprintf(&b, " · dir: %s", session.Cwd)
		}
		b.WriteString("\n")
		first := oneLine(session.FirstPrompt, sessionSearchFieldLen)
		writeSearchField(&b, "first prompt", first)
		if last := oneLine(session.LastPrompt, sessionSearchFieldLen); last != first {
			writeSearchField(&b, "last prompt", last)
		}
		writeSearchField(&b, "last reply", oneLine(session.LastMessage, sessionSearchFieldLen))
	}
	return b.String()
}

func writeSearchField(b *strings.Builder, label, text string) {
	if text != "" {
		fmt.Fprintf(b, "%s: %s\n", label, text)
	}
}

func oneLine(text string, limit int) string {
	return truncateRunes(strings.Join(strings.Fields(text), " "), limit)
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

func askClaudeForSessions(ctx context.Context, token, query string, sessions []api.ClaudeSession) ([]int, error) {
	ctx, cancel := context.WithTimeout(ctx, sessionSearchTimeout)
	defer cancel()
	prompt := sessionSearchPrompt(query, sessions)
	var lastErr error
	for _, model := range sessionSearchModels {
		text, code, err := claudeMessage(ctx, token, model, sessionSearchInstructions, prompt)
		if err == nil {
			return parseSessionPicks(text, len(sessions)), nil
		}
		lastErr = err
		if code == http.StatusUnauthorized || code == http.StatusForbidden || ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func claudeMessage(ctx context.Context, token, model, instructions, prompt string) (string, int, error) {
	request := map[string]any{
		"model":      model,
		"max_tokens": sessionSearchMaxTokens,
		"system": []map[string]string{
			{"type": "text", "text": claudeProbeSystem},
			{"type": "text", "text": instructions},
		},
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	}
	if thinksByDefault(model) {
		request["thinking"] = map[string]string{"type": "disabled"}
		request["output_config"] = map[string]string{"effort": "low"}
	}
	body, _ := json.Marshal(request)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claudeAPIBase()+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", claudeOAuthBeta)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("could not reach Claude: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", resp.StatusCode, fmt.Errorf("Claude rejected this account's token; sign in to it again in Settings")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", resp.StatusCode, fmt.Errorf("Claude's usage limit is reached for now")
	}
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode, fmt.Errorf("Claude answered %s", resp.Status)
	}
	var message struct {
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return "", resp.StatusCode, err
	}
	var text strings.Builder
	for _, block := range message.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	if strings.TrimSpace(text.String()) == "" {
		return "", resp.StatusCode, fmt.Errorf("Claude gave no answer (%s)", message.StopReason)
	}
	return text.String(), resp.StatusCode, nil
}

func thinksByDefault(model string) bool {
	return !strings.HasPrefix(model, "claude-haiku-4")
}

func parseSessionPicks(text string, count int) []int {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil
	}
	var answer struct {
		Matches []json.RawMessage `json:"matches"`
	}
	if json.Unmarshal([]byte(text[start:end+1]), &answer) != nil {
		return nil
	}
	seen := map[int]bool{}
	var picks []int
	for _, raw := range answer.Matches {
		number, err := strconv.Atoi(strings.Trim(string(raw), `"[] `))
		if err != nil || number < 1 || number > count || seen[number] {
			continue
		}
		seen[number] = true
		picks = append(picks, number-1)
		if len(picks) == sessionSearchMatches {
			break
		}
	}
	return picks
}
