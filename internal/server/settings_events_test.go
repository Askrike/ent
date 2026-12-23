package server

import (
	"net/http"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func settingsEventsAfter(t *testing.T, s *Server, act func()) []string {
	t.Helper()
	events := s.events.Subscribe()
	defer s.events.Unsubscribe(events)
	act()
	var users []string
	for {
		select {
		case e := <-events:
			if e.Type == api.EventSettings {
				users = append(users, e.UserID)
			}
		default:
			return users
		}
	}
}

func TestEnvAndTokenChangesTellTheOwnersOpenSettingsPages(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	for name, act := range map[string]func() *http.Response{
		"set a variable":    func() *http.Response { return callBody(s, "PUT", "/api/v1/env", token, `{"vars":{"US_KEY":"v"}}`).Result() },
		"delete a variable": func() *http.Response { return callBody(s, "DELETE", "/api/v1/env/US_KEY", token, "").Result() },
		"create a token":    func() *http.Response { return callBody(s, "POST", "/api/v1/tokens", token, `{"name":"laptop"}`).Result() },
	} {
		var res *http.Response
		users := settingsEventsAfter(t, s, func() { res = act() })
		if res.StatusCode >= 300 || len(users) != 1 || users[0] != alice.ID {
			t.Errorf("%s: status %d, settings events for %v", name, res.StatusCode, users)
		}
	}
}
