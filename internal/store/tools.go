package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/anforsm/bat.dev/internal/api"
)

var accountTools = []string{api.ToolBrowser, api.ToolDesktop}

func (s *Store) MoveAccountToolsToSandboxes(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE key LIKE 'user/%'`)
	if err != nil {
		return err
	}
	var keys []string
	disabled := map[string][]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			rows.Close()
			return err
		}
		parts := strings.Split(key, "/")
		if len(parts) != 3 || !slices.Contains(accountTools, parts[2]) {
			continue
		}
		keys = append(keys, key)
		var setting struct {
			Disabled bool `json:"disabled"`
		}
		if json.Unmarshal([]byte(value), &setting) == nil && setting.Disabled {
			disabled[parts[1]] = append(disabled[parts[1]], parts[2])
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for userID, tools := range disabled {
		sandboxes, err := s.ListUserSandboxes(ctx, userID)
		if err != nil {
			return err
		}
		changes := map[string]bool{}
		for _, tool := range tools {
			changes[tool] = false
		}
		for _, sb := range sandboxes {
			if err := s.SetSandboxTools(ctx, sb.ID, api.ApplyTools(sb.DisabledTools, changes)); err != nil {
				return err
			}
		}
	}
	for _, key := range keys {
		if err := s.DeleteSetting(ctx, key); err != nil {
			return err
		}
	}
	return nil
}
