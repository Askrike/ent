package server

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

var (
	channelTagPattern  = regexp.MustCompile(`(?s)^<channel source="(?:ent|plugin:ent:ent)"([^>]*)>\n?(.*?)\n?</channel>$`)
	channelAttrPattern = regexp.MustCompile(`([a-z_-]+)="([^"]*)"`)
	peerMessagePattern = regexp.MustCompile(`(?s)<cross-session-message([^>]*)>\n?(.*?)\n?</cross-session-message>`)
	unattendedPrefix   = "(Unattended: nobody is watching this turn. Make reasonable decisions yourself, and explain them in your reply.) "
	consultPrefix      = "(The user asked to be consulted: ask before acting on anything that matters, and wait for the answer.) "
)

func channelMessage(text string) (string, api.MessageFrom, bool) {
	m := channelTagPattern.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return "", api.MessageFrom{}, false
	}
	attrs := map[string]string{}
	for _, a := range channelAttrPattern.FindAllStringSubmatch(m[1], -1) {
		attrs[a[1]] = unescapeAttr(a[2])
	}
	from := api.MessageFrom{Kind: attrs["kind"], Sender: attrs["sender"], Routine: attrs["routine"], MessageID: attrs["msg_id"]}
	if from.Kind == "" {
		from.Kind = "api"
	}
	return m[2], from, true
}

var peerSocketPattern = regexp.MustCompile(`/cc-socks/(\d+)\.sock$`)

func peerMessageEvent(text string) (api.SessionEvent, bool) {
	m := peerMessagePattern.FindStringSubmatch(text)
	if m == nil {
		return api.SessionEvent{}, false
	}
	from := api.MessageFrom{Kind: "session"}
	for _, a := range channelAttrPattern.FindAllStringSubmatch(m[1], -1) {
		switch a[1] {
		case "from-name":
			from.Sender = unescapeAttr(a[2])
		case "from":
			if p := peerSocketPattern.FindStringSubmatch(a[2]); p != nil {
				from.PeerPID, _ = strconv.Atoi(p[1])
			}
		}
	}
	out, truncated := limitText(strings.TrimSpace(m[2]), sessionTextLimit)
	return api.SessionEvent{Kind: api.SessionUser, Text: out, Truncated: truncated, From: &from}, true
}

func unescapeAttr(v string) string {
	return strings.NewReplacer("&quot;", `"`, "&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(v)
}

func channelMessageID(text string) string {
	if _, from, ok := channelMessage(text); ok {
		return from.MessageID
	}
	return ""
}

func displayText(text string) string {
	text = strings.TrimPrefix(text, unattendedPrefix)
	return strings.TrimPrefix(text, consultPrefix)
}

func channelEvent(text string) (api.SessionEvent, bool) {
	body, from, ok := channelMessage(text)
	if !ok {
		return api.SessionEvent{}, false
	}
	out, truncated := limitText(displayText(body), sessionTextLimit)
	return api.SessionEvent{Kind: api.SessionUser, Text: out, Truncated: truncated, From: &from}, true
}

type peerNames struct {
	store     *store.Store
	sandboxID string
	titles    map[int]string
	loadedAt  time.Time
}

func (p *peerNames) name(ctx context.Context, from *api.MessageFrom) {
	title, ok := p.titles[from.PeerPID]
	if !ok && time.Since(p.loadedAt) > 5*time.Second {
		p.load(ctx)
		title, ok = p.titles[from.PeerPID]
	}
	if ok && (title != "" || from.Sender == "") {
		from.Sender = title
	}
}

func (p *peerNames) load(ctx context.Context) {
	p.loadedAt = time.Now()
	sessions, err := p.store.SandboxSessions(ctx, p.sandboxID)
	if err != nil {
		return
	}
	p.titles = map[int]string{}
	for _, sess := range sessions {
		if sess.PID <= 0 {
			continue
		}
		title := strings.TrimSpace(strings.SplitN(sess.Title, "\n", 2)[0])
		if title == "" && len(sess.ID) >= 8 {
			title = "Session " + sess.ID[:8]
		}
		p.titles[sess.PID] = title

	}
}
