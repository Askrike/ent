package slack

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/brand"
)

var APIBase = "https://slack.com/api/"

var httpClient = &http.Client{Timeout: 20 * time.Second}

type APIError struct {
	Method string
	Code   string
	Detail string
}

func (e *APIError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("slack %s: %s (%s)", e.Method, e.Code, e.Detail)
	}
	return fmt.Sprintf("slack %s: %s", e.Method, e.Code)
}

func IsCode(err error, code string) bool {
	var e *APIError
	return errors.As(err, &e) && e.Code == code
}

type envelope struct {
	OK               bool            `json:"ok"`
	Error            string          `json:"error"`
	Errors           json.RawMessage `json:"errors"`
	ResponseMetadata struct {
		Messages []string `json:"messages"`
	} `json:"response_metadata"`
}

func Call(ctx context.Context, token, method string, params any, out any) error {
	body, _ := json.Marshal(params)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, APIBase+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return do(req, method, out)
}

func CallForm(ctx context.Context, method string, form url.Values, basicUser, basicPass string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, APIBase+method, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basicUser != "" {
		req.SetBasicAuth(basicUser, basicPass)
	}
	return do(req, method, out)
}

func do(req *http.Request, method string, out any) error {
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return &APIError{Method: method, Code: "ratelimited", Detail: "retry after " + resp.Header.Get("Retry-After") + "s"}
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("slack %s: %s", method, resp.Status)
	}
	if !env.OK {
		detail := strings.Join(env.ResponseMetadata.Messages, "; ")
		if detail == "" && len(env.Errors) > 0 && string(env.Errors) != "null" {
			detail = string(env.Errors)
		}
		return &APIError{Method: method, Code: env.Error, Detail: detail}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

const maxSignatureAge = 5 * time.Minute

func Verify(signingSecret string, header http.Header, body []byte, now time.Time) error {
	ts := header.Get("X-Slack-Request-Timestamp")
	sig := header.Get("X-Slack-Signature")
	if ts == "" || sig == "" {
		return errors.New("missing Slack signature")
	}
	secs, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errors.New("bad Slack timestamp")
	}
	if d := now.Sub(time.Unix(secs, 0)); d > maxSignatureAge || d < -maxSignatureAge {
		return errors.New("stale Slack request")
	}
	mac := hmac.New(sha256.New, []byte(signingSecret))
	mac.Write([]byte("v0:" + ts + ":"))
	mac.Write(body)
	want := "v0=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(sig)) {
		return errors.New("bad Slack signature")
	}
	return nil
}

func Sign(signingSecret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(signingSecret))
	mac.Write([]byte("v0:" + strconv.FormatInt(ts, 10) + ":"))
	mac.Write(body)
	return "v0=" + hex.EncodeToString(mac.Sum(nil))
}

var BotScopes = []string{
	"app_mentions:read",
	"channels:history",
	"channels:read",
	"groups:history",
	"groups:read",
	"im:history",
	"im:read",
	"im:write",
	"mpim:history",
	"mpim:read",
	"chat:write",
	"reactions:read",
	"reactions:write",
	"users:read",
	"team:read",
}

var UserScopes = []string{"openid", "profile", "email"}

var BotEvents = []string{"app_mention", "message.channels", "message.groups", "message.im", "message.mpim", "reaction_added"}

func Manifest(name, baseURL string) map[string]any {
	return map[string]any{
		"_metadata": map[string]any{"major_version": 1, "minor_version": 1},
		"display_information": map[string]any{
			"name":             name,
			"description":      "Talk to Claude in your ent sandboxes from Slack.",
			"long_description": "Mention @" + name + " in a channel or send it a direct message, and Claude works on it in one of your ent sandboxes and answers in the thread. Replies in the thread go to the same session. Connect your Slack account in ent under Settings → Apps first.",
			"background_color": brand.Background,
		},
		"features": map[string]any{
			"bot_user": map[string]any{"display_name": name, "always_online": true},
			"app_home": map[string]any{"home_tab_enabled": false, "messages_tab_enabled": true, "messages_tab_read_only_enabled": false},
		},
		"oauth_config": map[string]any{
			"redirect_urls": []string{baseURL + "/api/v1/slack/oauth/callback"},
			"scopes":        map[string]any{"bot": BotScopes, "user": UserScopes},
		},
		"settings": map[string]any{
			"event_subscriptions":    map[string]any{"request_url": baseURL + "/hooks/slack/events", "bot_events": BotEvents},
			"interactivity":          map[string]any{"is_enabled": true, "request_url": baseURL + "/hooks/slack/interactive"},
			"org_deploy_enabled":     false,
			"socket_mode_enabled":    false,
			"token_rotation_enabled": false,
		},
	}
}

func CreateAppURL(manifest map[string]any) string {
	raw, _ := json.Marshal(manifest)
	return "https://api.slack.com/apps?new_app=1&manifest_json=" + url.QueryEscape(string(raw))
}

var (
	mdLink     = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)
	mdBold     = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	mdBoldAlt  = regexp.MustCompile(`__([^_\n]+)__`)
	mdHeading  = regexp.MustCompile(`(?m)^#{1,6}\s+(.+)$`)
	mdStrike   = regexp.MustCompile(`~~([^~\n]+)~~`)
	mdItalic   = regexp.MustCompile(`(^|[^*\w])\*([^*\n]+)\*([^*\w]|$)`)
	mdBullet   = regexp.MustCompile(`(?m)^(\s*)[-*]\s+`)
	mdFenceTag = regexp.MustCompile("(?m)^```[a-zA-Z0-9_+-]+$")
)

func Mrkdwn(md string) string {
	var out strings.Builder
	parts := strings.Split(md, "```")
	for i, part := range parts {
		if i > 0 {
			out.WriteString("```")
		}
		if i%2 == 1 {
			if nl := strings.IndexByte(part, '\n'); nl >= 0 && !strings.ContainsAny(strings.TrimSpace(part[:nl]), " \t") {
				part = part[nl:]
			}
			out.WriteString(part)
			continue
		}
		out.WriteString(inlineMrkdwn(part))
	}
	return mdFenceTag.ReplaceAllString(out.String(), "```")
}

func inlineMrkdwn(s string) string {
	codes := strings.Split(s, "`")
	for i := range codes {
		if i%2 == 1 {
			continue
		}
		t := escape(codes[i])
		t = mdLink.ReplaceAllString(t, "<$2|$1>")
		t = mdItalic.ReplaceAllString(t, "${1}_${2}_${3}")
		t = mdBold.ReplaceAllString(t, "*$1*")
		t = mdBoldAlt.ReplaceAllString(t, "*$1*")
		t = mdHeading.ReplaceAllString(t, "*$1*")
		t = mdStrike.ReplaceAllString(t, "~$1~")
		t = mdBullet.ReplaceAllString(t, "$1• ")
		codes[i] = t
	}
	return strings.Join(codes, "`")
}

func escape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	return strings.ReplaceAll(s, ">", "&gt;")
}

func Unescape(s string) string {
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	return strings.ReplaceAll(s, "&amp;", "&")
}

func Chunks(text string, limit int) []string {
	var out []string
	for len(text) > limit {
		cut := strings.LastIndex(text[:limit], "\n\n")
		if cut < limit/2 {
			cut = strings.LastIndex(text[:limit], "\n")
		}
		if cut < limit/2 {
			cut = limit
		}
		out = append(out, strings.TrimRight(text[:cut], "\n"))
		text = strings.TrimLeft(text[cut:], "\n")
	}
	if strings.TrimSpace(text) != "" {
		out = append(out, text)
	}
	return out
}

var mentionPattern = regexp.MustCompile(`<@([UW][A-Z0-9]+)(\|[^>]*)?>`)

func StripMention(text, botUserID string) string {
	text = strings.ReplaceAll(text, "<@"+botUserID+">", "")
	return strings.TrimSpace(text)
}

func Mentions(text string) []string {
	var ids []string
	for _, m := range mentionPattern.FindAllStringSubmatch(text, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

var slackLink = regexp.MustCompile(`<((?:https?|mailto):[^|>]+)\|([^>]+)>|<((?:https?|mailto):[^>]+)>`)

func PlainText(text string) string {
	text = slackLink.ReplaceAllStringFunc(text, func(m string) string {
		sub := slackLink.FindStringSubmatch(m)
		if sub[1] != "" {
			return sub[2] + " (" + sub[1] + ")"
		}
		return sub[3]
	})
	return Unescape(text)
}

func Permalink(domain, channel, ts string) string {
	if domain == "" {
		return ""
	}
	return "https://" + domain + ".slack.com/archives/" + channel + "/p" + strings.ReplaceAll(ts, ".", "")
}
