package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/brand"
	"github.com/Askrike/ent/internal/slack"
	"github.com/Askrike/ent/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeSlack struct {
	*httptest.Server
	mu    sync.Mutex
	calls []fakeSlackCall
}

type fakeSlackCall struct {
	method string
	params map[string]any
}

func newFakeSlack(t *testing.T) *fakeSlack {
	f := &fakeSlack{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/api/")
		params := map[string]any{}
		raw, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			json.Unmarshal(raw, &params)
		} else if _, mediaParams, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && mediaParams["boundary"] != "" {
			form, err := multipart.NewReader(bytes.NewReader(raw), mediaParams["boundary"]).ReadForm(8 << 20)
			if err == nil {
				for k, v := range form.Value {
					params[k] = v[0]
				}
				for k, files := range form.File {
					params[k] = files[0].Size
				}
			}
			params["authorization"] = r.Header.Get("Authorization")
		} else {
			form, _ := url.ParseQuery(string(raw))
			for k := range form {
				params[k] = form.Get(k)
			}
		}
		f.mu.Lock()
		f.calls = append(f.calls, fakeSlackCall{method: method, params: params})
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch method {
		case "apps.manifest.create":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "app_id": "ANEW", "credentials": map[string]any{"client_id": "333.444", "client_secret": "cs", "signing_secret": "ss"}})
		case "chat.postMessage":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "ts": "1700000099.000100"})
		case "oauth.v2.access":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "access_token": "xoxb-new", "bot_user_id": "UBOT2", "team": map[string]any{"id": "T9", "name": "Beta"}})
		case "auth.test":
			if params["token"] != "xoxb-from-slack" {
				json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid_auth"})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "team_id": "T7", "team": "Gamma", "user_id": "UBOT7", "bot_id": "B7"})
		case "bots.info":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "bot": map[string]any{"app_id": "A1"}})
		case "openid.connect.token":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "access_token": "xoxp-openid"})
		case "openid.connect.userInfo":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "https://slack.com/user_id": "UME", "https://slack.com/team_id": "T1", "https://slack.com/team_name": "Acme", "name": "Me"})
		case "users.info":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "user": map[string]any{"name": "karl", "profile": map[string]any{"display_name": "Karl"}}})
		case "conversations.list":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "channels": []map[string]any{{"id": "CFEEDBACK1", "name": "feedback", "is_member": true}}})
		case "users.conversations":
			channels := []map[string]any{}
			if params["user"] == "UKARL" {
				channels = append(channels, map[string]any{"id": "CFEEDBACK1"})
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "channels": channels})
		case "conversations.info":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "channel": map[string]any{"id": params["channel"], "is_im": true, "user": "UKARL"}})
		case "conversations.history":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "messages": []map[string]any{
				{"user": "UOTHER", "text": "the &lt;login&gt; button is broken", "ts": "1700000002.000200", "reply_count": 2},
				{"user": "UOTHER", "text": "dark mode please", "ts": "1700000001.000100"},
			}})
		default:
			json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	old := slack.APIBase
	slack.APIBase = f.URL + "/api/"
	t.Cleanup(func() {
		slack.APIBase = old
		f.Close()
	})
	return f
}

func (f *fakeSlack) called(method string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, c := range f.calls {
		if c.method == method {
			out = append(out, c.params)
		}
	}
	return out
}

func (f *fakeSlack) waitFor(t *testing.T, method string, n int) []map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := f.called(method); len(got) >= n {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("Slack %s was called %d times, want %d", method, len(f.called(method)), n)
	return nil
}

const testSigningSecret = "signing-secret"

func setupSlack(t *testing.T, s *Server, admin api.User) {
	t.Helper()
	body := `{"appId":"A1","clientId":"111.222","clientSecret":"client-secret","signingSecret":"` + testSigningSecret + `"}`
	rec := httptest.NewRecorder()
	s.handleAdminSlackApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/slack/app", strings.NewReader(body)), admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("configure Slack: %d %s", rec.Code, rec.Body)
	}
	sealed, _ := s.sealApp("slack-install:T1", "xoxb-test")
	s.changeSlackOrg(t.Context(), func(o *slackOrg) error {
		o.Installations = append(o.Installations, slackInstall{SlackInstallation: api.SlackInstallation{TeamID: "T1", TeamName: "Acme", TeamDomain: "acme", BotUserID: "UBOT"}, Sealed: sealed})
		return nil
	})
}

func signedSlackRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	ts := time.Now().Unix()
	req := httptest.NewRequest(http.MethodPost, "/hooks/slack/events", bytes.NewBufferString(body))
	req.Header.Set("X-Slack-Request-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("X-Slack-Signature", slack.Sign(testSigningSecret, ts, []byte(body)))
	return req
}

func TestSlackAppCreatedFromConfigTokenGetsEntsPicture(t *testing.T) {
	s := newTestServer(t)
	fake := newFakeSlack(t)
	admin := addUser(t, s, "admin", true)
	rec := httptest.NewRecorder()
	s.handleAdminSlackApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/slack/app", strings.NewReader(`{"configToken":"xoxe-config"}`)), admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("create Slack app: %d %s", rec.Code, rec.Body)
	}
	icons := fake.called("apps.icon.set")
	if len(icons) != 1 {
		t.Fatalf("apps.icon.set called %d times, want 1", len(icons))
	}
	got := icons[0]
	if got["app_id"] != "ANEW" || got["authorization"] != "Bearer xoxe-config" || got["file"] != int64(len(brand.Avatar)) {
		t.Fatalf("apps.icon.set got %v", got)
	}
}

func TestSlackURLVerificationAndSignatures(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.handleSlackEvents(rec, httptest.NewRequest(http.MethodPost, "/hooks/slack/events", strings.NewReader(`{"type":"url_verification","challenge":"abc123"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "abc123") {
		t.Fatalf("challenge: %d %s", rec.Code, rec.Body)
	}
	newFakeSlack(t)
	setupSlack(t, s, addUser(t, s, "admin", true))
	forged := httptest.NewRequest(http.MethodPost, "/hooks/slack/events", strings.NewReader(`{"type":"event_callback"}`))
	forged.Header.Set("X-Slack-Request-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	forged.Header.Set("X-Slack-Signature", "v0=deadbeef")
	rec = httptest.NewRecorder()
	s.handleSlackEvents(rec, forged)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("forged request got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	s.handleSlackEvents(rec, signedSlackRequest(t, `{"type":"event_callback","team_id":"T1","event_id":"Ev0","event":{"type":"reaction_added","user":"U1"}}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("signed request got %d", rec.Code)
	}
}

func TestSlackMentionFromUnlinkedUserAsksToLink(t *testing.T) {
	s := newTestServer(t)
	f := newFakeSlack(t)
	setupSlack(t, s, addUser(t, s, "admin", true))
	rec := httptest.NewRecorder()
	s.handleSlackEvents(rec, signedSlackRequest(t, `{"type":"event_callback","team_id":"T1","event_id":"Ev1","event":{"type":"app_mention","user":"UNKNOWN","text":"<@UBOT> fix it","channel":"C1","ts":"1700000000.000100"}}`))
	got := f.waitFor(t, "chat.postEphemeral", 1)
	if got[0]["user"] != "UNKNOWN" || !strings.Contains(got[0]["text"].(string), "/api/v1/slack/link?team=T1") {
		t.Fatalf("ephemeral: %+v", got[0])
	}
	rec = httptest.NewRecorder()
	s.handleSlackEvents(rec, signedSlackRequest(t, `{"type":"event_callback","team_id":"T1","event_id":"Ev1","event":{"type":"app_mention","user":"UNKNOWN","text":"<@UBOT> fix it","channel":"C1","ts":"1700000000.000100"}}`))
	time.Sleep(100 * time.Millisecond)
	if n := len(f.called("chat.postEphemeral")); n != 1 {
		t.Fatalf("a retried event was handled again: %d", n)
	}
}

func TestSlackThreadReplyGoesToSessionAndAnswerComesBack(t *testing.T) {
	s := newTestServer(t)
	f := newFakeSlack(t)
	admin := addUser(t, s, "admin", true)
	setupSlack(t, s, admin)
	s.saveSlackLink(t.Context(), admin.ID, api.SlackLink{TeamID: "T1", SlackUserID: "UKARL", SlackName: "Karl"})
	sb := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbslack", Name: "box", UserID: admin.ID, State: api.SandboxRunning, CreatedAt: time.Now()}}
	if err := s.store.CreateSandbox(t.Context(), sb); err != nil {
		t.Fatal(err)
	}
	sess, err := s.store.EnsureSession(t.Context(), store.SessionRecord{ID: newSessionKey(), ClaudeID: "claude-1", UserID: admin.ID, SandboxID: sb.ID, Origin: slackOrigin})
	if err != nil {
		t.Fatal(err)
	}
	s.store.SetSettingJSON(t.Context(), slackThreadKey("T1", "C1", "1700000000.000100", admin.ID), slackThread{Team: "T1", Channel: "C1", Root: "1700000000.000100", UserID: admin.ID, SandboxID: sb.ID, ClaudeID: "claude-1", SessionKey: sess.ID})

	rec := httptest.NewRecorder()
	s.handleSlackEvents(rec, signedSlackRequest(t, `{"type":"event_callback","team_id":"T1","event_id":"Ev2","event":{"type":"message","channel_type":"channel","user":"UKARL","text":"also check the footer","channel":"C1","ts":"1700000005.000100","thread_ts":"1700000000.000100"}}`))
	f.waitFor(t, "reactions.add", 1)
	var m store.MessageRecord
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		msgs, _ := s.store.SessionMessages(t.Context(), sess.ID, 10)
		if len(msgs) == 1 {
			m = msgs[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if m.Kind != api.KindSlack || m.Text != "also check the footer" || m.Author != "Karl" {
		t.Fatalf("queued message: %+v", m.Message)
	}

	m.Status = api.MessageDelivered
	s.slackDeliverReply(t.Context(), sess, m, "Fixed **the footer**. See [the PR](https://github.com/x/y/pull/1).")
	posts := f.called("chat.postMessage")
	if len(posts) != 1 {
		t.Fatalf("posts: %+v", posts)
	}
	text := posts[0]["text"].(string)
	if posts[0]["thread_ts"] != "1700000000.000100" || !strings.Contains(text, "*the footer*") || !strings.Contains(text, "<https://github.com/x/y/pull/1|the PR>") || !strings.Contains(text, "/sandboxes/box/sessions/claude-1") {
		t.Fatalf("reply: %+v", posts[0])
	}
	s.slackDeliverReply(t.Context(), sess, m, "again")
	if len(f.called("chat.postMessage")) != 1 {
		t.Fatal("the same message was answered in Slack twice")
	}
}

func TestSlackToolsReadAndPost(t *testing.T) {
	s := newTestServer(t)
	f := newFakeSlack(t)
	admin := addUser(t, s, "admin", true)
	other := addUser(t, s, "other", false)
	setupSlack(t, s, admin)
	if tools := s.appTools(t.Context(), admin.ID); len(tools.Tools) != 0 {
		t.Fatalf("Slack tools before linking: %+v", tools.Tools)
	}
	s.saveSlackLink(t.Context(), admin.ID, api.SlackLink{TeamID: "T1", SlackUserID: "UKARL"})
	tools := s.appTools(t.Context(), admin.ID)
	if len(tools.Tools) != len(slackTools) || tools.Tools[0].Name != "slack_add_reaction" {
		t.Fatalf("Slack tools: %+v", tools.Tools)
	}
	if len(s.appTools(t.Context(), other.ID).Tools) != 0 {
		t.Fatal("an unlinked user got Slack tools")
	}
	res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "slack_read_channel", Arguments: json.RawMessage(`{"channel":"#feedback"}`)})
	if res.IsError {
		t.Fatalf("read: %+v", res.Content)
	}
	raw := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(raw, "dark mode please") || strings.Index(raw, "dark mode") > strings.Index(raw, "button is broken") || !strings.Contains(raw, "the <login> button") {
		t.Fatalf("read output: %s", raw)
	}
	if hist := f.called("conversations.history"); hist[0]["channel"] != "CFEEDBACK1" {
		t.Fatalf("history channel: %+v", hist[0])
	}
	res = s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "slack_post_message", Arguments: json.RawMessage(`{"channel":"CFEEDBACK1","text":"Shipped the fix","thread_ts":"1700000002.000200"}`)})
	if res.IsError {
		t.Fatalf("post: %+v", res.Content)
	}
	if post := f.called("chat.postMessage"); post[0]["thread_ts"] != "1700000002.000200" || post[0]["channel"] != "CFEEDBACK1" {
		t.Fatalf("post params: %+v", post[0])
	}
}

func TestSplitSandboxPrefix(t *testing.T) {
	name, rest := splitSandboxPrefix("in claude-home: fix the login")
	if name != "claude-home" || rest != "fix the login" {
		t.Fatalf("got %q %q", name, rest)
	}
	name, rest = splitSandboxPrefix("in the login page the button is gone")
	if name != "" || rest != "in the login page the button is gone" {
		t.Fatalf("got %q %q", name, rest)
	}
}

func TestSlackInstallFromPastedBotToken(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "admin", true)
	newFakeSlack(t)
	setupSlack(t, s, admin)
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleAdminAddSlackInstall(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/slack/installations", strings.NewReader(body)), admin))
		return rec
	}
	if rec := post(`{"botToken":"xoxp-user"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("user token: %d %s", rec.Code, rec.Body)
	}
	if rec := post(`{"botToken":"xoxb-wrong"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_auth") {
		t.Fatalf("rejected token: %d %s", rec.Code, rec.Body)
	}
	rec := post(`{"botToken":" xoxb-from-slack "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	in, token, ok := s.slackInstall(t.Context(), "T7")
	if !ok || token != "xoxb-from-slack" || in.TeamName != "Gamma" || in.BotUserID != "UBOT7" || in.InstalledBy != admin.Login {
		t.Fatalf("installation = %+v token %q ok %v", in, token, ok)
	}
	s.changeSlackOrg(t.Context(), func(o *slackOrg) error {
		o.AppID = "A2"
		return nil
	})
	if rec := post(`{"botToken":"xoxb-from-slack"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "A1") {
		t.Fatalf("token of another app: %d %s", rec.Code, rec.Body)
	}
}

func TestConnectAppSlackWaitsForSetupInChatAndFinishesWhenLinked(t *testing.T) {
	s := newTestServer(t)
	newFakeSlack(t)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	sandbox := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb", Name: "sb", UserID: admin.ID}}

	early, _ := s.createAppRequest(t.Context(), store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb2", UserID: member.ID}}, api.AppConnectCreate{App: "Slack"})
	if !early.Done || !strings.Contains(early.Message, "admin") {
		t.Fatalf("member before setup: %+v", early)
	}

	created, err := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "slack.com", Reason: "to read #feedback", ToolUseID: "toolu_slack", ClaudeID: "c1"})
	if err != nil || created.Done || created.Request == nil {
		t.Fatalf("admin request: %+v %v", created, err)
	}
	req := *created.Request
	if req.AppID != "slack" || req.AuthKind != "slack" || req.State != api.AppRequestAsking || !strings.HasSuffix(req.ConnectURL, "/settings/apps#slack") {
		t.Fatalf("request = %+v", req)
	}

	body := `{"appId":"A1","clientId":"111.222","clientSecret":"client-secret","signingSecret":"` + testSigningSecret + `"}`
	rec := httptest.NewRecorder()
	s.handleAdminSlackApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/slack/app", strings.NewReader(body)), admin))
	rec = httptest.NewRecorder()
	s.handleAdminAddSlackInstall(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/slack/installations", strings.NewReader(`{"botToken":"xoxb-from-slack"}`)), admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("token install: %d %s", rec.Code, rec.Body)
	}
	if got, _ := s.appRequest(req.ID); got.State != api.AppRequestAsking {
		t.Fatalf("finished before the account was linked: %+v", got)
	}
	if tools := s.slackAppTools(t.Context(), admin.ID); len(tools) != 0 {
		t.Fatalf("tools before linking: %d", len(tools))
	}

	s.saveSlackLink(t.Context(), admin.ID, api.SlackLink{TeamID: "T7", TeamName: "Gamma", SlackUserID: "UADMIN"})
	if got, _ := s.appRequest(req.ID); got.State != api.AppRequestConnected {
		t.Fatalf("after linking: %+v", got)
	}
	if tools := s.slackAppTools(t.Context(), admin.ID); len(tools) == 0 {
		t.Fatal("no Slack tools after linking")
	}
	again, _ := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "Slack"})
	if !again.Done || !strings.Contains(again.Message, "mcp__apps__slack_") {
		t.Fatalf("connected again: %+v", again)
	}
}

func TestIsSlackAppName(t *testing.T) {
	for name, want := range map[string]bool{"Slack": true, " slack.com ": true, "https://slack.com/apps": true, "acme.slack.com": true, "slackware": false, "linear": false} {
		if got := isSlackAppName(name); got != want {
			t.Errorf("isSlackAppName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestSlackLinkFinishesWhenTheBrowserDropsTheFirstCallback(t *testing.T) {
	s := newTestServer(t)
	newFakeSlack(t)
	admin := addUser(t, s, "admin", true)
	setupSlack(t, s, admin)
	state := s.newSlackState(t.Context(), "link", admin.ID, "")
	target := "/api/v1/slack/oauth/callback?code=from-slack&state=" + state

	dropped, cancel := context.WithCancel(context.Background())
	cancel()
	first := httptest.NewRecorder()
	s.handleSlackCallback(first, httptest.NewRequest(http.MethodGet, target, nil).WithContext(dropped))
	if links := s.userSlackLinks(t.Context(), admin.ID); len(links) != 1 || links[0].SlackUserID != "UME" {
		t.Fatalf("links after a dropped callback: %+v (%d %s)", links, first.Code, first.Body)
	}
	second := httptest.NewRecorder()
	s.handleSlackCallback(second, httptest.NewRequest(http.MethodGet, target, nil))
	if second.Code != http.StatusOK || !strings.Contains(second.Body.String(), "Slack is linked") {
		t.Fatalf("repeated callback: %d %s", second.Code, second.Body)
	}
}

func TestSlackToolsOnlyUseChannelsTheCallerIsIn(t *testing.T) {
	s := newTestServer(t)
	f := newFakeSlack(t)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	setupSlack(t, s, admin)
	s.saveSlackLink(t.Context(), member.ID, api.SlackLink{TeamID: "T1", SlackUserID: "UNEW"})
	for _, call := range []api.AppToolCall{
		{Name: "slack_read_channel", Arguments: json.RawMessage(`{"channel":"#feedback"}`)},
		{Name: "slack_read_thread", Arguments: json.RawMessage(`{"channel":"CFEEDBACK1","ts":"1700000002.000200"}`)},
		{Name: "slack_post_message", Arguments: json.RawMessage(`{"channel":"CFEEDBACK1","text":"hi"}`)},
		{Name: "slack_add_reaction", Arguments: json.RawMessage(`{"channel":"CFEEDBACK1","ts":"1","name":"eyes"}`)},
		{Name: "slack_read_channel", Arguments: json.RawMessage(`{"channel":"DKARLSDM01"}`)},
	} {
		res := s.callAppTool(t.Context(), member.ID, call)
		if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "not in that Slack channel") {
			t.Fatalf("%s %s by a non-member: %+v", call.Name, call.Arguments, res.Content)
		}
	}
	res := s.callAppTool(t.Context(), member.ID, api.AppToolCall{Name: "slack_list_channels"})
	if res.IsError || strings.Contains(res.Content[0].(*mcp.TextContent).Text, "feedback") {
		t.Fatalf("list for a non-member: %+v", res.Content)
	}
	if len(f.called("conversations.history")) != 0 || len(f.called("conversations.replies")) != 0 || len(f.called("chat.postMessage")) != 0 || len(f.called("reactions.add")) != 0 {
		t.Fatal("Slack was read or written for a non-member")
	}
	s.saveSlackLink(t.Context(), admin.ID, api.SlackLink{TeamID: "T1", SlackUserID: "UKARL"})
	if res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "slack_read_channel", Arguments: json.RawMessage(`{"channel":"DKARLSDM01"}`)}); res.IsError {
		t.Fatalf("own DM with the bot: %+v", res.Content)
	}
	res = s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "slack_list_channels"})
	if res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "#feedback") {
		t.Fatalf("list for a member: %+v", res.Content)
	}
}

func TestMembersAddSlackToTheirOwnWorkspace(t *testing.T) {
	s := newTestServer(t)
	newFakeSlack(t)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	stranger := addUser(t, s, "stranger", false)
	setupSlack(t, s, admin)
	status := func(u api.User) api.SlackStatus {
		rec := httptest.NewRecorder()
		s.handleSlackStatus(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/slack", nil), u))
		var out api.SlackStatus
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	if st := status(member); st.InstallURL == "" || len(st.Installations) != 0 {
		t.Fatalf("member before installing: %+v", st)
	}
	rec := httptest.NewRecorder()
	s.handleSlackInstall(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/slack/install", nil), member))
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "https://slack.com/oauth/v2/authorize?") {
		t.Fatalf("member install: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if _, err := s.saveSlackInstall(t.Context(), member.ID, "xoxb-beta", "T9", "Beta", "UBOT9"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.saveSlackInstall(t.Context(), stranger.ID, "xoxb-beta2", "T9", "Beta", "UBOT9"); err != nil {
		t.Fatal(err)
	}
	if in, token, _ := s.slackInstall(t.Context(), "T9"); in.InstallerID != member.ID || in.InstalledBy != member.Login || token != "xoxb-beta2" {
		t.Fatalf("reinstall took over the workspace: %+v %q", in, token)
	}
	st := status(member)
	if len(st.Installations) != 1 || st.Installations[0].TeamID != "T9" || !st.Installations[0].Removable {
		t.Fatalf("member sees %+v", st.Installations)
	}
	if st := status(stranger); len(st.Installations) != 0 {
		t.Fatalf("someone else's workspace leaked: %+v", st.Installations)
	}
	s.saveSlackLink(t.Context(), stranger.ID, api.SlackLink{TeamID: "T9", SlackUserID: "USTRANGER"})
	if st := status(stranger); len(st.Installations) != 1 || st.Installations[0].Removable {
		t.Fatalf("linked teammate sees %+v", st.Installations)
	}
	if st := status(admin); len(st.Installations) != 2 || !st.Installations[1].Removable {
		t.Fatalf("admin sees %+v", st.Installations)
	}
	remove := func(u api.User, team string) int {
		req := withUser(httptest.NewRequest(http.MethodDelete, "/api/v1/slack/installations/"+team, nil), u)
		req.SetPathValue("team", team)
		rec := httptest.NewRecorder()
		s.handleDeleteSlackInstall(rec, req)
		return rec.Code
	}
	if code := remove(stranger, "T9"); code != http.StatusNotFound {
		t.Fatalf("teammate removed the workspace: %d", code)
	}
	if code := remove(member, "T1"); code != http.StatusNotFound {
		t.Fatalf("member removed the admin's workspace: %d", code)
	}
	if code := remove(member, "T9"); code != http.StatusNoContent {
		t.Fatalf("installer could not remove: %d", code)
	}
	if _, _, ok := s.slackInstall(t.Context(), "T9"); ok {
		t.Fatal("workspace still installed")
	}
}
