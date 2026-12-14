package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Askrike/ent/internal/apps"
)

const (
	appsPendingSetting  = "apps.pending"
	slackPendingSetting = "slack.pending"
	pendingWriteTimeout = 5 * time.Second
)

type storedAppAuth struct {
	UserID    string         `json:"userId"`
	AppID     string         `json:"appId"`
	Verifier  string         `json:"verifier"`
	RequestID string         `json:"requestId,omitempty"`
	ReturnTo  string         `json:"returnTo,omitempty"`
	Discovery apps.Discovery `json:"discovery"`
	Client    apps.Client    `json:"client"`
	Scopes    []string       `json:"scopes,omitempty"`
	Expires   time.Time      `json:"expires"`
	Used      bool           `json:"used,omitempty"`
}

func (p pendingAuth) MarshalJSON() ([]byte, error) {
	return json.Marshal(storedAppAuth{p.userID, p.appID, p.verifier, p.requestID, p.returnTo, p.discovery, p.client, p.scopes, p.expires, p.used})
}

func (p *pendingAuth) UnmarshalJSON(b []byte) error {
	var v storedAppAuth
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*p = pendingAuth{v.UserID, v.AppID, v.Verifier, v.RequestID, v.ReturnTo, v.Discovery, v.Client, v.Scopes, v.Expires, v.Used}
	return nil
}

type storedSlackPending struct {
	Kind     string    `json:"kind"`
	UserID   string    `json:"userId"`
	ReturnTo string    `json:"returnTo,omitempty"`
	Expires  time.Time `json:"expires"`
	Used     bool      `json:"used,omitempty"`
}

func (p slackPending) MarshalJSON() ([]byte, error) {
	return json.Marshal(storedSlackPending{p.kind, p.userID, p.returnTo, p.expires, p.used})
}

func (p *slackPending) UnmarshalJSON(b []byte) error {
	var v storedSlackPending
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*p = slackPending{v.Kind, v.UserID, v.ReturnTo, v.Expires, v.Used}
	return nil
}

func (s *Server) loadPending(ctx context.Context, key string, into any) {
	if _, err := s.store.SettingJSON(ctx, key, into); err != nil {
		s.log.Warn("pending sign-ins could not be read", "setting", key, "err", err)
	}
}

func (s *Server) savePending(ctx context.Context, key string, items any, empty bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pendingWriteTimeout)
	defer cancel()
	var err error
	if empty {
		err = s.store.DeleteSetting(ctx, key)
	} else {
		err = s.store.SetSettingJSON(ctx, key, items)
	}
	if err != nil {
		s.log.Warn("pending sign-ins could not be saved", "setting", key, "err", err)
	}
}

func (s *Server) appsPendingLocked(ctx context.Context) {
	s.apps.init()
	if s.apps.pendingLoaded {
		return
	}
	s.apps.pendingLoaded = true
	saved := map[string]pendingAuth{}
	s.loadPending(ctx, appsPendingSetting, &saved)
	for k, v := range saved {
		if _, ok := s.apps.pending[k]; !ok {
			s.apps.pending[k] = v
		}
	}
}

func (s *Server) saveAppsPendingLocked(ctx context.Context) {
	s.savePending(ctx, appsPendingSetting, s.apps.pending, len(s.apps.pending) == 0)
}

func (s *Server) slackPendingLocked(ctx context.Context) {
	s.slack.init()
	if s.slack.pendingLoaded {
		return
	}
	s.slack.pendingLoaded = true
	saved := map[string]slackPending{}
	s.loadPending(ctx, slackPendingSetting, &saved)
	for k, v := range saved {
		if _, ok := s.slack.pending[k]; !ok {
			s.slack.pending[k] = v
		}
	}
}

func (s *Server) saveSlackPendingLocked(ctx context.Context) {
	s.savePending(ctx, slackPendingSetting, s.slack.pending, len(s.slack.pending) == 0)
}
