package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/brand"
	"github.com/Askrike/ent/internal/slack"
)

const (
	slackOrgSetting   = "slack.org"
	slackLinksSetting = "slack.links"
	slackDefaultBot   = "ent"
	slackAuthTTL      = 15 * time.Minute
)

type slackOrg struct {
	AppID         string         `json:"appId,omitempty"`
	ClientID      string         `json:"clientId,omitempty"`
	BotName       string         `json:"botName,omitempty"`
	Sealed        []byte         `json:"sealed,omitempty"`
	Installations []slackInstall `json:"installations,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
}

type slackSecrets struct {
	ClientSecret  string `json:"clientSecret"`
	SigningSecret string `json:"signingSecret"`
}

type slackInstall struct {
	api.SlackInstallation
	InstallerID string `json:"installerId,omitempty"`
	Sealed      []byte `json:"sealed"`
}

type slackLinkRecord struct {
	api.SlackLink
	UserID string `json:"userId"`
}

type slackPending struct {
	kind     string
	userID   string
	returnTo string
	expires  time.Time
	used     bool
}

type slackState struct {
	mu            sync.Mutex
	pending       map[string]slackPending
	pendingLoaded bool
	seen          map[string]time.Time
	names         map[string]string
	membership    map[string]slackMembership
	orgMu         sync.Mutex
	linksMu       sync.Mutex
	threadMu      sync.Mutex
}

func (st *slackState) init() {
	if st.pending == nil {
		st.pending = map[string]slackPending{}
		st.seen = map[string]time.Time{}
		st.names = map[string]string{}
	}
}

func (s *Server) slackOrg(ctx context.Context) slackOrg {
	var o slackOrg
	s.store.SettingJSON(ctx, slackOrgSetting, &o)
	if o.BotName == "" {
		o.BotName = slackDefaultBot
	}
	return o
}

func (s *Server) changeSlackOrg(ctx context.Context, change func(*slackOrg) error) error {
	s.slack.orgMu.Lock()
	defer s.slack.orgMu.Unlock()
	o := s.slackOrg(ctx)
	if err := change(&o); err != nil {
		return err
	}
	if err := s.store.SetSettingJSON(ctx, slackOrgSetting, o); err != nil {
		return err
	}
	s.events.Publish(api.Event{Type: api.EventApps})
	return nil
}

func (s *Server) slackSecrets(o slackOrg) (slackSecrets, bool) {
	var sec slackSecrets
	if o.ClientID == "" || s.openApp("slack-app", o.Sealed, &sec) != nil || sec.SigningSecret == "" {
		return sec, false
	}
	return sec, true
}

func (s *Server) slackInstall(ctx context.Context, teamID string) (slackInstall, string, bool) {
	for _, in := range s.slackOrg(ctx).Installations {
		if in.TeamID == teamID {
			var token string
			if s.openApp("slack-install:"+teamID, in.Sealed, &token) != nil || token == "" {
				return in, "", false
			}
			return in, token, true
		}
	}
	return slackInstall{}, "", false
}

func (s *Server) slackLinks(ctx context.Context) map[string]slackLinkRecord {
	links := map[string]slackLinkRecord{}
	s.store.SettingJSON(ctx, slackLinksSetting, &links)
	return links
}

func slackLinkKey(team, user string) string {
	return team + ":" + user
}

func (s *Server) changeSlackLinks(ctx context.Context, change func(map[string]slackLinkRecord)) error {
	s.slack.linksMu.Lock()
	defer s.slack.linksMu.Unlock()
	links := s.slackLinks(ctx)
	change(links)
	if err := s.store.SetSettingJSON(ctx, slackLinksSetting, links); err != nil {
		return err
	}
	s.events.Publish(api.Event{Type: api.EventApps})
	return nil
}

func (s *Server) slackLink(ctx context.Context, team, user string) (slackLinkRecord, bool) {
	l, ok := s.slackLinks(ctx)[slackLinkKey(team, user)]
	return l, ok
}

func (s *Server) userSlackLinks(ctx context.Context, userID string) []api.SlackLink {
	out := []api.SlackLink{}
	for _, l := range s.slackLinks(ctx) {
		if l.UserID == userID {
			out = append(out, l.SlackLink)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LinkedAt.Before(out[j].LinkedAt) })
	return out
}

func (s *Server) slackRedirectURL() string {
	return s.cfg.BaseURL + "/api/v1/slack/oauth/callback"
}

func (s *Server) slackManifest(botName string) map[string]any {
	return slack.Manifest(botName, s.cfg.BaseURL)
}

func (s *Server) handleSlackStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := principalFrom(ctx).user
	o := s.slackOrg(ctx)
	_, configured := s.slackSecrets(o)
	out := api.SlackStatus{
		Configured:    configured,
		AppID:         o.AppID,
		BotName:       o.BotName,
		Installations: []api.SlackInstallation{},
		Links:         s.userSlackLinks(ctx, user.ID),
		Admin:         user.Admin,
		EventsURL:     s.cfg.BaseURL + "/hooks/slack/events",
		RedirectURL:   s.slackRedirectURL(),
	}
	linked := map[string]bool{}
	for _, l := range out.Links {
		linked[l.TeamID] = true
	}
	for _, in := range o.Installations {
		if !user.Admin && in.InstallerID != user.ID && !linked[in.TeamID] {
			continue
		}
		shown := in.SlackInstallation
		shown.Removable = user.Admin || in.InstallerID == user.ID
		out.Installations = append(out.Installations, shown)
	}
	if configured {
		out.LinkURL = s.cfg.BaseURL + "/api/v1/slack/link"
		out.InstallURL = s.cfg.BaseURL + "/api/v1/slack/install"
	}
	if user.Admin {
		manifest := s.slackManifest(o.BotName)
		raw, _ := json.MarshalIndent(manifest, "", "  ")
		out.Manifest = string(raw)
		out.CreateAppURL = slack.CreateAppURL(manifest)
	}
	writeJSON(w, http.StatusOK, out)
}

type manifestCreated struct {
	AppID       string `json:"app_id"`
	Credentials struct {
		ClientID      string `json:"client_id"`
		ClientSecret  string `json:"client_secret"`
		SigningSecret string `json:"signing_secret"`
	} `json:"credentials"`
}

func (s *Server) handleAdminSlackApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req api.SlackAppRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	botName := strings.TrimSpace(req.BotName)
	if botName == "" {
		botName = s.slackOrg(ctx).BotName
	}
	var appID, clientID string
	var sec slackSecrets
	if token := strings.TrimSpace(req.ConfigToken); token != "" {
		raw, _ := json.Marshal(s.slackManifest(botName))
		var created manifestCreated
		if err := slack.CallForm(ctx, "apps.manifest.create", url.Values{"token": {token}, "manifest": {string(raw)}}, "", "", &created); err != nil {
			writeError(w, http.StatusBadGateway, "Slack did not create the app: "+err.Error())
			return
		}
		appID, clientID = created.AppID, created.Credentials.ClientID
		if err := slack.SetIcon(ctx, token, appID, brand.Avatar); err != nil {
			s.log.Warn("Slack app created without ent's picture", "app", appID, "err", err)
		}
		sec = slackSecrets{ClientSecret: created.Credentials.ClientSecret, SigningSecret: created.Credentials.SigningSecret}
	} else {
		appID, clientID = strings.TrimSpace(req.AppID), strings.TrimSpace(req.ClientID)
		sec = slackSecrets{ClientSecret: strings.TrimSpace(req.ClientSecret), SigningSecret: strings.TrimSpace(req.SigningSecret)}
		if clientID == "" || sec.ClientSecret == "" || sec.SigningSecret == "" {
			writeError(w, http.StatusBadRequest, "paste a Slack app configuration token, or the app's client ID, client secret and signing secret")
			return
		}
	}
	sealed, err := s.sealApp("slack-app", sec)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	err = s.changeSlackOrg(ctx, func(o *slackOrg) error {
		if o.ClientID != clientID {
			o.Installations = nil
		}
		o.AppID, o.ClientID, o.BotName, o.Sealed = appID, clientID, botName, sealed
		o.CreatedAt = time.Now().UTC()
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.handleSlackStatus(w, r)
}

func (s *Server) handleAdminDeleteSlackApp(w http.ResponseWriter, r *http.Request) {
	defer s.slackAccessChanged(r.Context(), s.slackTeamMembers(r.Context(), "")...)
	if err := s.store.DeleteSetting(r.Context(), slackOrgSetting); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Publish(api.Event{Type: api.EventApps})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminDeleteSlackInstall(w http.ResponseWriter, r *http.Request) {
	s.removeSlackInstall(w, r, "")
}

func (s *Server) handleDeleteSlackInstall(w http.ResponseWriter, r *http.Request) {
	s.removeSlackInstall(w, r, currentUserID(r))
}

func (s *Server) removeSlackInstall(w http.ResponseWriter, r *http.Request, installerID string) {
	team := r.PathValue("team")
	members := s.slackTeamMembers(r.Context(), team)
	removed := false
	err := s.changeSlackOrg(r.Context(), func(o *slackOrg) error {
		o.Installations = slices.DeleteFunc(o.Installations, func(in slackInstall) bool {
			match := in.TeamID == team && (installerID == "" || in.InstallerID == installerID)
			removed = removed || match
			return match
		})
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !removed && installerID != "" {
		writeError(w, http.StatusNotFound, "you did not add @ent to that workspace; only the person who added it or an admin can remove it")
		return
	}
	s.slackAccessChanged(r.Context(), members...)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) newSlackState(ctx context.Context, kind, userID, returnTo string) string {
	state := randomHex(16)
	s.slack.mu.Lock()
	defer s.slack.mu.Unlock()
	s.slackPendingLocked(ctx)
	now := time.Now()
	for k, p := range s.slack.pending {
		if now.After(p.expires) {
			delete(s.slack.pending, k)
		}
	}
	s.slack.pending[state] = slackPending{kind: kind, userID: userID, returnTo: returnTo, expires: now.Add(slackAuthTTL)}
	s.saveSlackPendingLocked(ctx)
	return state
}

func (s *Server) handleSlackInstall(w http.ResponseWriter, r *http.Request) {
	user := principalFrom(r.Context()).user
	o := s.slackOrg(r.Context())
	if _, ok := s.slackSecrets(o); !ok {
		appPage(w, http.StatusConflict, "Slack is not set up yet", "An admin must first create the Slack app in Settings → Apps → Slack.", "/settings/apps")
		return
	}
	state := s.newSlackState(r.Context(), "install", user.ID, safeReturn(r.URL.Query().Get("return")))
	q := url.Values{
		"client_id":    {o.ClientID},
		"scope":        {strings.Join(slack.BotScopes, ",")},
		"user_scope":   {""},
		"redirect_uri": {s.slackRedirectURL()},
		"state":        {state},
	}
	if team := r.URL.Query().Get("team"); team != "" {
		q.Set("team", team)
	}
	http.Redirect(w, r, "https://slack.com/oauth/v2/authorize?"+q.Encode(), http.StatusFound)
}

func (s *Server) handleSlackLinkStart(w http.ResponseWriter, r *http.Request) {
	user := principalFrom(r.Context()).user
	o := s.slackOrg(r.Context())
	if _, ok := s.slackSecrets(o); !ok {
		appPage(w, http.StatusConflict, "Slack is not set up yet", "An admin must first add the Slack app in Settings → Apps → Slack.", "/settings/apps")
		return
	}
	state := s.newSlackState(r.Context(), "link", user.ID, safeReturn(r.URL.Query().Get("return")))
	q := url.Values{
		"response_type": {"code"},
		"scope":         {"openid profile email"},
		"client_id":     {o.ClientID},
		"redirect_uri":  {s.slackRedirectURL()},
		"state":         {state},
		"nonce":         {randomHex(8)},
	}
	if team := r.URL.Query().Get("team"); team != "" {
		q.Set("team", team)
	}
	http.Redirect(w, r, "https://slack.com/openid/connect/authorize?"+q.Encode(), http.StatusFound)
}

type slackV2Access struct {
	AccessToken string `json:"access_token"`
	BotUserID   string `json:"bot_user_id"`
	Team        struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"team"`
	AuthedUser struct {
		ID string `json:"id"`
	} `json:"authed_user"`
}

type slackOpenIDToken struct {
	AccessToken string `json:"access_token"`
}

type slackOpenIDUser struct {
	UserID     string `json:"https://slack.com/user_id"`
	TeamID     string `json:"https://slack.com/team_id"`
	TeamName   string `json:"https://slack.com/team_name"`
	TeamDomain string `json:"https://slack.com/team_domain"`
	Name       string `json:"name"`
}

func (s *Server) handleSlackCallback(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := callbackContext(r)
	defer cancel()
	r = r.WithContext(ctx)
	q := r.URL.Query()
	s.slack.mu.Lock()
	s.slackPendingLocked(ctx)
	p, ok := s.slack.pending[q.Get("state")]
	if ok && !p.used {
		used := p
		used.used = true
		s.slack.pending[q.Get("state")] = used
		s.saveSlackPendingLocked(ctx)
	}
	s.slack.mu.Unlock()
	if !ok || time.Now().After(p.expires) {
		s.log.Warn("Slack callback without a live state", "known", ok, "error", q.Get("error"))
		s.unknownSlackCallback(w, r)
		return
	}
	if p.used {
		s.repeatedSlackCallback(w, r, p)
		return
	}
	if e := q.Get("error"); e != "" {
		s.log.Warn("Slack refused the sign-in", "kind", p.kind, "error", e)
		appPage(w, http.StatusBadRequest, "Slack was not connected", e, "/settings/apps")
		return
	}
	o := s.slackOrg(ctx)
	sec, ok := s.slackSecrets(o)
	if !ok {
		appPage(w, http.StatusConflict, "Slack is not set up", "The Slack app was removed while you were signing in.", "/settings/apps")
		return
	}
	switch p.kind {
	case "install":
		s.finishSlackInstall(w, r, o, sec, p, q.Get("code"))
	case "link":
		s.finishSlackLink(w, r, o, sec, p, q.Get("code"))
	}
}

func (s *Server) unknownSlackCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("code") != "" && q.Get("error") == "" {
		if who, ok := s.authenticate(r); ok && !who.scoped() {
			if _, configured := s.slackSecrets(s.slackOrg(r.Context())); configured {
				http.Redirect(w, r, "/api/v1/slack/install?"+url.Values{"return": {"/settings/apps?slack=installed"}}.Encode(), http.StatusFound)
				return
			}
		}
	}
	appPage(w, http.StatusBadRequest, "This Slack link expired", "Slack sent you here without a sign-in that ent started. Add ent to Slack with the Add to Slack button in Settings → Apps → Slack, not from Slack's own app settings.", "/settings/apps")
}

func (s *Server) repeatedSlackCallback(w http.ResponseWriter, r *http.Request, p slackPending) {
	ctx := r.Context()
	started := p.expires.Add(-slackAuthTTL)
	deadline := time.Now().Add(appRepeatWait)
	for {
		if title, message, ok := s.slackFinishedSince(ctx, p, started); ok {
			if p.returnTo != "" {
				http.Redirect(w, r, p.returnTo, http.StatusFound)
				return
			}
			appPage(w, http.StatusOK, title, message, "")
			return
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	appPage(w, http.StatusBadRequest, "This Slack link was already used", "Check Slack in Settings → Apps, or start again from there.", "/settings/apps")
}

func (s *Server) slackFinishedSince(ctx context.Context, p slackPending, started time.Time) (string, string, bool) {
	o := s.slackOrg(ctx)
	switch p.kind {
	case "install":
		linked := map[string]bool{}
		for _, l := range s.userSlackLinks(ctx, p.userID) {
			linked[l.TeamID] = true
		}
		for _, in := range o.Installations {
			if in.InstalledAt.After(started) && (in.InstallerID == p.userID || linked[in.TeamID]) {
				return "@" + o.BotName + " is in " + in.TeamName, "Mention @" + o.BotName + " in a channel (invite it first with /invite @" + o.BotName + ") or send it a direct message.", true
			}
		}
	case "link":
		for _, link := range s.slackLinks(ctx) {
			if link.UserID == p.userID && link.LinkedAt.After(started) {
				return "Slack is linked", "Mention @" + o.BotName + " in Slack and Claude works on it in your sandbox.", true
			}
		}
	}
	return "", "", false
}

func (s *Server) finishSlackInstall(w http.ResponseWriter, r *http.Request, o slackOrg, sec slackSecrets, p slackPending, code string) {
	ctx := r.Context()
	var access slackV2Access
	if err := slack.CallForm(ctx, "oauth.v2.access", url.Values{"code": {code}, "redirect_uri": {s.slackRedirectURL()}}, o.ClientID, sec.ClientSecret, &access); err != nil {
		s.log.Warn("Slack install failed", "step", "oauth.v2.access", "err", err)
		appPage(w, http.StatusBadGateway, "ent was not added to Slack", err.Error(), "/settings/apps")
		return
	}
	install, err := s.saveSlackInstall(ctx, p.userID, access.AccessToken, access.Team.ID, access.Team.Name, access.BotUserID)
	if err != nil {
		s.log.Warn("Slack install failed", "step", "save", "team", access.Team.ID, "err", err)
		appPage(w, http.StatusInternalServerError, "ent was not added to Slack", err.Error(), "/settings/apps")
		return
	}
	if access.AuthedUser.ID != "" {
		name := s.slackUserName(ctx, access.AccessToken, access.AuthedUser.ID)
		s.saveSlackLink(ctx, p.userID, api.SlackLink{TeamID: install.TeamID, TeamName: install.TeamName, SlackUserID: access.AuthedUser.ID, SlackName: name})
	}
	if p.returnTo != "" {
		http.Redirect(w, r, p.returnTo, http.StatusFound)
		return
	}
	appPage(w, http.StatusOK, "@"+o.BotName+" is in "+install.TeamName, "Mention @"+o.BotName+" in a channel (invite it first with /invite @"+o.BotName+") or send it a direct message. Your Slack account is linked; teammates link theirs in Settings → Apps → Slack.", "")
}

func (s *Server) saveSlackInstall(ctx context.Context, installerID, token, teamID, teamName, botUserID string) (slackInstall, error) {
	if teamID == "" || token == "" {
		return slackInstall{}, errors.New("Slack did not say which workspace ent was added to")
	}
	domain := ""
	var info struct {
		Team struct {
			Name   string `json:"name"`
			Domain string `json:"domain"`
		} `json:"team"`
	}
	if slack.Call(ctx, token, "team.info", map[string]any{}, &info) == nil {
		domain = info.Team.Domain
		teamName = cmpOr(teamName, info.Team.Name)
	}
	sealed, err := s.sealApp("slack-install:"+teamID, token)
	if err != nil {
		return slackInstall{}, err
	}
	installer, _ := s.store.User(ctx, installerID)
	install := slackInstall{SlackInstallation: api.SlackInstallation{TeamID: teamID, TeamName: cmpOr(teamName, teamID), TeamDomain: domain, BotUserID: botUserID, InstalledBy: installer.Login, InstalledAt: time.Now().UTC()}, InstallerID: installerID, Sealed: sealed}
	err = s.changeSlackOrg(ctx, func(o *slackOrg) error {
		for _, in := range o.Installations {
			if in.TeamID == install.TeamID && in.InstallerID != "" {
				install.InstallerID, install.InstalledBy = in.InstallerID, in.InstalledBy
			}
		}
		o.Installations = slices.DeleteFunc(o.Installations, func(in slackInstall) bool { return in.TeamID == install.TeamID })
		o.Installations = append(o.Installations, install)
		return nil
	})
	if err == nil {
		s.slackAccessChanged(ctx, append(s.slackTeamMembers(ctx, teamID), installerID)...)
	}
	return install, err
}

type slackAuthTest struct {
	TeamID string `json:"team_id"`
	Team   string `json:"team"`
	UserID string `json:"user_id"`
	BotID  string `json:"bot_id"`
}

type slackBotInfo struct {
	Bot struct {
		AppID string `json:"app_id"`
	} `json:"bot"`
}

func (s *Server) handleAdminAddSlackInstall(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req api.SlackInstallRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token := strings.TrimSpace(req.BotToken)
	if !strings.HasPrefix(token, "xoxb-") {
		writeError(w, http.StatusBadRequest, "paste the Bot User OAuth Token, which starts with xoxb-")
		return
	}
	o := s.slackOrg(ctx)
	if _, ok := s.slackSecrets(o); !ok {
		writeError(w, http.StatusConflict, errSlackNotSetUp.Error())
		return
	}
	var who slackAuthTest
	if err := slack.CallForm(ctx, "auth.test", url.Values{"token": {token}}, "", "", &who); err != nil {
		writeError(w, http.StatusBadRequest, "Slack did not accept the token: "+err.Error())
		return
	}
	if who.BotID == "" || who.TeamID == "" {
		writeError(w, http.StatusBadRequest, "that is not a bot token for a workspace")
		return
	}
	var bot slackBotInfo
	if err := slack.CallForm(ctx, "bots.info", url.Values{"token": {token}, "bot": {who.BotID}}, "", "", &bot); err != nil {
		writeError(w, http.StatusBadGateway, "Slack did not say which app the token belongs to: "+err.Error())
		return
	}
	if o.AppID != "" && bot.Bot.AppID != o.AppID {
		writeError(w, http.StatusBadRequest, "that token belongs to Slack app "+cmpOr(bot.Bot.AppID, "unknown")+", not "+o.AppID)
		return
	}
	auditTarget(r, "slack", who.TeamID, who.Team)
	if _, err := s.saveSlackInstall(ctx, principalFrom(ctx).user.ID, token, who.TeamID, who.Team, who.UserID); err != nil {
		s.log.Warn("Slack install failed", "step", "save", "team", who.TeamID, "err", err)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.handleSlackStatus(w, r)
}

func (s *Server) finishSlackLink(w http.ResponseWriter, r *http.Request, o slackOrg, sec slackSecrets, p slackPending, code string) {
	ctx := r.Context()
	var tok slackOpenIDToken
	if err := slack.CallForm(ctx, "openid.connect.token", url.Values{"code": {code}, "redirect_uri": {s.slackRedirectURL()}, "client_id": {o.ClientID}, "client_secret": {sec.ClientSecret}}, "", "", &tok); err != nil {
		s.log.Warn("Slack link failed", "step", "openid.connect.token", "err", err)
		appPage(w, http.StatusBadGateway, "Slack was not linked", err.Error(), "/settings/apps")
		return
	}
	var who slackOpenIDUser
	if err := slack.Call(ctx, tok.AccessToken, "openid.connect.userInfo", map[string]any{}, &who); err != nil || who.UserID == "" || who.TeamID == "" {
		msg := "Slack did not say who you are"
		if err != nil {
			msg = err.Error()
		}
		appPage(w, http.StatusBadGateway, "Slack was not linked", msg, "/settings/apps")
		return
	}
	s.saveSlackLink(ctx, p.userID, api.SlackLink{TeamID: who.TeamID, TeamName: who.TeamName, SlackUserID: who.UserID, SlackName: who.Name})
	msg := "Mention @" + o.BotName + " in Slack and Claude works on it in your sandbox."
	if _, _, ok := s.slackInstall(ctx, who.TeamID); !ok {
		msg = "Your account is linked, but @" + o.BotName + " is not installed in " + cmpOr(who.TeamName, "that workspace") + " yet. Add it with Add to Slack in Settings → Apps → Slack."
	}
	if p.returnTo != "" {
		http.Redirect(w, r, p.returnTo, http.StatusFound)
		return
	}
	appPage(w, http.StatusOK, "Slack is linked", msg, "")
}

func (s *Server) saveSlackLink(ctx context.Context, userID string, link api.SlackLink) {
	link.LinkedAt = time.Now().UTC()
	s.changeSlackLinks(ctx, func(links map[string]slackLinkRecord) {
		key := slackLinkKey(link.TeamID, link.SlackUserID)
		if old, ok := links[key]; ok && old.UserID == userID {
			link.DefaultSandbox = old.DefaultSandbox
		}
		links[key] = slackLinkRecord{SlackLink: link, UserID: userID}
	})
	s.slackAccessChanged(ctx, userID)
}

func (s *Server) handleUpdateSlackLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := currentUserID(r)
	var req api.SlackLinkUpdate
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.DefaultSandbox)
	if name != "" {
		sb, err := s.store.Sandbox(ctx, name)
		if err != nil || sb.UserID != userID {
			writeError(w, http.StatusBadRequest, "no sandbox called "+name)
			return
		}
		name = sb.Name
	}
	found := false
	s.changeSlackLinks(ctx, func(links map[string]slackLinkRecord) {
		key := slackLinkKey(r.PathValue("team"), r.PathValue("user"))
		if l, ok := links[key]; ok && l.UserID == userID {
			l.DefaultSandbox = name
			links[key] = l
			found = true
		}
	})
	if !found {
		writeError(w, http.StatusNotFound, "no such Slack link")
		return
	}
	writeJSON(w, http.StatusOK, s.userSlackLinks(ctx, userID))
}

func (s *Server) handleDeleteSlackLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := currentUserID(r)
	admin := principalFrom(ctx).user.Admin
	owner := ""
	s.changeSlackLinks(ctx, func(links map[string]slackLinkRecord) {
		key := slackLinkKey(r.PathValue("team"), r.PathValue("user"))
		if l, ok := links[key]; ok && (l.UserID == userID || admin) {
			owner = l.UserID
			delete(links, key)
		}
	})
	s.slackAccessChanged(ctx, owner)
	w.WriteHeader(http.StatusNoContent)
}

var errSlackNotSetUp = errors.New("Slack is not set up on this ent server")

func (s *Server) slackUserName(ctx context.Context, token, user string) string {
	s.slack.mu.Lock()
	s.slack.init()
	name, ok := s.slack.names[user]
	s.slack.mu.Unlock()
	if ok {
		return name
	}
	var info struct {
		User struct {
			Name    string `json:"name"`
			Profile struct {
				DisplayName string `json:"display_name"`
				RealName    string `json:"real_name"`
			} `json:"profile"`
		} `json:"user"`
	}
	if err := slack.CallForm(ctx, "users.info", url.Values{"token": {token}, "user": {user}}, "", "", &info); err != nil {
		return user
	}
	name = cmpOr(info.User.Profile.DisplayName, info.User.Profile.RealName, info.User.Name, user)
	s.slack.mu.Lock()
	s.slack.names[user] = name
	s.slack.mu.Unlock()
	return name
}

func (s *Server) forgetSlackLinks(ctx context.Context, userID string) {
	err := s.changeSlackLinks(ctx, func(links map[string]slackLinkRecord) {
		for key, link := range links {
			if link.UserID == userID {
				delete(links, key)
			}
		}
	})
	if err != nil {
		s.log.Warn("removing a deleted user's Slack links failed", "user", userID, "err", err)
	}
}
