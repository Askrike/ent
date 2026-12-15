package api

import "time"

type SlackStatus struct {
	Configured    bool                `json:"configured"`
	AppID         string              `json:"appId,omitempty"`
	BotName       string              `json:"botName"`
	Installations []SlackInstallation `json:"installations"`
	Links         []SlackLink         `json:"links"`
	Admin         bool                `json:"admin"`
	CreateAppURL  string              `json:"createAppUrl,omitempty"`
	Manifest      string              `json:"manifest,omitempty"`
	InstallURL    string              `json:"installUrl,omitempty"`
	LinkURL       string              `json:"linkUrl,omitempty"`
	EventsURL     string              `json:"eventsUrl"`
	RedirectURL   string              `json:"redirectUrl"`
}

type SlackInstallation struct {
	TeamID      string    `json:"teamId"`
	TeamName    string    `json:"teamName"`
	TeamDomain  string    `json:"teamDomain,omitempty"`
	BotUserID   string    `json:"botUserId"`
	InstalledBy string    `json:"installedBy,omitempty"`
	InstalledAt time.Time `json:"installedAt"`
	Removable   bool      `json:"removable,omitempty"`
}

type SlackLink struct {
	TeamID         string    `json:"teamId"`
	TeamName       string    `json:"teamName,omitempty"`
	SlackUserID    string    `json:"slackUserId"`
	SlackName      string    `json:"slackName,omitempty"`
	DefaultSandbox string    `json:"defaultSandbox,omitempty"`
	LinkedAt       time.Time `json:"linkedAt"`
}

type SlackAppRequest struct {
	ConfigToken   string `json:"configToken,omitempty"`
	AppID         string `json:"appId,omitempty"`
	ClientID      string `json:"clientId,omitempty"`
	ClientSecret  string `json:"clientSecret,omitempty"`
	SigningSecret string `json:"signingSecret,omitempty"`
	BotName       string `json:"botName,omitempty"`
}

type SlackLinkUpdate struct {
	DefaultSandbox string `json:"defaultSandbox"`
}

type SlackInstallRequest struct {
	BotToken string `json:"botToken"`
}
