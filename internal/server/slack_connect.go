package server

import (
	"context"
	"strings"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	slackAppID       = "slack"
	slackAuthKind    = "slack"
	slackToolsInMind = "Slack is connected. Its tools are in this session as mcp__apps__slack_*."
)

func isSlackAppName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.TrimPrefix(strings.TrimPrefix(n, "https://"), "www.")
	return n == "slack" || n == "slack.com" || strings.HasPrefix(n, "slack.com/") || strings.HasSuffix(n, ".slack.com")
}

func (s *Server) createSlackRequest(ctx context.Context, rec store.SandboxRecord, in api.AppConnectCreate) (api.AppConnectResult, error) {
	if len(s.slackTeamsFor(ctx, rec.UserID)) > 0 {
		return api.AppConnectResult{Done: true, Message: slackToolsInMind}, nil
	}
	user, _ := s.store.User(ctx, rec.UserID)
	o := s.slackOrg(ctx)
	_, configured := s.slackSecrets(o)
	if !user.Admin && !configured {
		return api.AppConnectResult{Done: true, Message: "Slack is not set up on this ent server yet. Ask an admin of the server to create the Slack app; after that the user can add @" + o.BotName + " to their own workspace."}, nil
	}
	settings := s.cfg.BaseURL + "/settings/apps#slack"
	return s.askToConnect(ctx, rec, in, connectTarget{id: slackAppID, name: "Slack", domain: "slack.com", authKind: slackAuthKind, url: func(string) string { return settings }}), nil
}

func (s *Server) slackAccessChanged(ctx context.Context, userIDs ...string) {
	seen := map[string]bool{}
	for _, userID := range userIDs {
		if userID == "" || seen[userID] {
			continue
		}
		seen[userID] = true
		s.bumpApps(userID)
		if len(s.slackTeamsFor(ctx, userID)) > 0 {
			s.finishAppRequests(userID, slackAppID, "", api.AppRequestConnected, "")
		}
	}
}

func (s *Server) slackTeamMembers(ctx context.Context, teamID string) []string {
	var out []string
	for _, l := range s.slackLinks(ctx) {
		if teamID == "" || l.TeamID == teamID {
			out = append(out, l.UserID)
		}
	}
	return out
}
