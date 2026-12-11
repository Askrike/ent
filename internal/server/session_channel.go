package server

import (
	"regexp"
	"strings"

	"github.com/anforsm/bat.dev/internal/api"
)

var (
	channelTagPattern  = regexp.MustCompile(`(?s)^<channel source="(?:bat|plugin:bat:bat)"([^>]*)>\n?(.*?)\n?</channel>$`)
	channelAttrPattern = regexp.MustCompile(`([a-z_]+)="([^"]*)"`)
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
