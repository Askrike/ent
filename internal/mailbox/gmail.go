package mailbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Gmail struct {
	api
}

func NewGmail(base string, client *http.Client) *Gmail {
	return &Gmail{api{base: base, client: client}}
}

func (g *Gmail) Name() string { return "Gmail" }

type gmailHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type gmailPart struct {
	PartID   string        `json:"partId"`
	MimeType string        `json:"mimeType"`
	Filename string        `json:"filename"`
	Headers  []gmailHeader `json:"headers"`
	Body     struct {
		Size         int64  `json:"size"`
		Data         string `json:"data"`
		AttachmentID string `json:"attachmentId"`
	} `json:"body"`
	Parts []gmailPart `json:"parts"`
}

type gmailMessage struct {
	ID           string    `json:"id"`
	ThreadID     string    `json:"threadId"`
	LabelIDs     []string  `json:"labelIds"`
	Snippet      string    `json:"snippet"`
	InternalDate string    `json:"internalDate"`
	Payload      gmailPart `json:"payload"`
}

type gmailLabel struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	MessagesTotal  int    `json:"messagesTotal"`
	MessagesUnread int    `json:"messagesUnread"`
}

func (g *Gmail) Account(ctx context.Context) (string, error) {
	var out struct {
		EmailAddress string `json:"emailAddress"`
	}
	err := g.do(ctx, http.MethodGet, "/users/me/profile", nil, nil, &out)
	return out.EmailAddress, err
}

func (g *Gmail) labelID(ctx context.Context, folder string) (string, error) {
	labels, err := g.labels(ctx)
	if err != nil {
		return "", err
	}
	for _, l := range labels {
		if l.ID == folder || strings.EqualFold(l.Name, folder) {
			return l.ID, nil
		}
	}
	return "", fmt.Errorf("there is no Gmail label called %q; list_folders shows them", folder)
}

func (g *Gmail) labels(ctx context.Context) ([]gmailLabel, error) {
	var out struct {
		Labels []gmailLabel `json:"labels"`
	}
	err := g.do(ctx, http.MethodGet, "/users/me/labels", nil, nil, &out)
	return out.Labels, err
}

func (g *Gmail) Search(ctx context.Context, q Query) ([]Message, error) {
	v := url.Values{"maxResults": {strconv.Itoa(q.Max)}}
	if q.Text != "" {
		v.Set("q", q.Text)
	}
	if q.Folder != "" {
		id, err := g.labelID(ctx, q.Folder)
		if err != nil {
			return nil, err
		}
		v.Set("labelIds", id)
	}
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := g.do(ctx, http.MethodGet, "/users/me/messages?"+v.Encode(), nil, nil, &list); err != nil {
		return nil, err
	}
	names, _ := g.labelNames(ctx)
	out := make([]Message, len(list.Messages))
	errs := make([]error, len(list.Messages))
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, m := range list.Messages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			var raw gmailMessage
			path := "/users/me/messages/" + url.PathEscape(m.ID) + "?format=metadata&metadataHeaders=From&metadataHeaders=To&metadataHeaders=Subject&metadataHeaders=Date"
			if errs[i] = g.do(ctx, http.MethodGet, path, nil, nil, &raw); errs[i] == nil {
				out[i] = raw.message(names)
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (g *Gmail) labelNames(ctx context.Context) (map[string]string, error) {
	labels, err := g.labels(ctx)
	names := map[string]string{}
	for _, l := range labels {
		names[l.ID] = l.Name
	}
	return names, err
}

func (g *Gmail) Message(ctx context.Context, id string) (Message, error) {
	var raw gmailMessage
	if err := g.do(ctx, http.MethodGet, "/users/me/messages/"+url.PathEscape(id)+"?format=full", nil, nil, &raw); err != nil {
		return Message{}, err
	}
	names, _ := g.labelNames(ctx)
	return raw.message(names), nil
}

func (g *Gmail) Thread(ctx context.Context, id string) ([]Message, error) {
	var raw struct {
		Messages []gmailMessage `json:"messages"`
	}
	if err := g.do(ctx, http.MethodGet, "/users/me/threads/"+url.PathEscape(id)+"?format=full", nil, nil, &raw); err != nil {
		return nil, err
	}
	names, _ := g.labelNames(ctx)
	out := make([]Message, len(raw.Messages))
	for i, m := range raw.Messages {
		out[i] = m.message(names)
	}
	return out, nil
}

func (g *Gmail) Folders(ctx context.Context) ([]Folder, error) {
	labels, err := g.labels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Folder, len(labels))
	for i, l := range labels {
		kind := ""
		if l.Type == "system" {
			kind = "(system)"
		}
		out[i] = Folder{ID: l.ID, Name: l.Name, Kind: kind, Unread: l.MessagesUnread, Total: l.MessagesTotal}
	}
	return out, nil
}

func (g *Gmail) compose(ctx context.Context, d Draft) ([]byte, string, error) {
	var threadID, inReplyTo, references string
	if d.ReplyToID != "" {
		var orig gmailMessage
		path := "/users/me/messages/" + url.PathEscape(d.ReplyToID) + "?format=metadata&metadataHeaders=From&metadataHeaders=Reply-To&metadataHeaders=To&metadataHeaders=Cc&metadataHeaders=Subject&metadataHeaders=Message-ID&metadataHeaders=References"
		if err := g.do(ctx, http.MethodGet, path, nil, nil, &orig); err != nil {
			return nil, "", err
		}
		h := orig.Payload.header
		threadID = orig.ThreadID
		inReplyTo = h("Message-ID")
		references = strings.TrimSpace(h("References") + " " + inReplyTo)
		if d.Subject == "" {
			d.Subject = replySubject(h("Subject"))
		}
		if len(d.To) == 0 {
			sender := parseList(h("Reply-To"))
			if len(sender) == 0 {
				sender = parseList(h("From"))
			}
			d.To = sender
			if d.ReplyAll {
				me, _ := g.Account(ctx)
				d.To = withoutAddresses(append(sender, parseList(h("To"))...), me)
				d.Cc = withoutAddresses(append(d.Cc, parseList(h("Cc"))...), append([]string{me}, emails(d.To)...)...)
			}
		}
	}
	if len(d.To)+len(d.Cc)+len(d.Bcc) == 0 {
		return nil, "", fmt.Errorf("the message has no recipients")
	}
	var b bytes.Buffer
	header := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\r\n", name, value)
		}
	}
	header("To", headerAddresses(d.To))
	header("Cc", headerAddresses(d.Cc))
	header("Bcc", headerAddresses(d.Bcc))
	header("Subject", mime.QEncoding.Encode("utf-8", cleanHeader(d.Subject)))
	header("In-Reply-To", cleanHeader(inReplyTo))
	header("References", cleanHeader(references))
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=UTF-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	qp.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(d.Body, "\r\n", "\n"), "\n", "\r\n")))
	qp.Close()
	return b.Bytes(), threadID, nil
}

func headerAddresses(list []Address) string {
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = a.header()
	}
	return strings.Join(parts, ", ")
}

func emails(list []Address) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.Email
	}
	return out
}

func parseList(raw string) []Address {
	list, err := mail.ParseAddressList(raw)
	if err != nil {
		return nil
	}
	out := make([]Address, len(list))
	for i, a := range list {
		out[i] = Address{Name: a.Name, Email: a.Address}
	}
	return out
}

type gmailOutgoing struct {
	Raw      string `json:"raw"`
	ThreadID string `json:"threadId,omitempty"`
}

func (g *Gmail) CreateDraft(ctx context.Context, d Draft) (Sent, error) {
	raw, thread, err := g.compose(ctx, d)
	if err != nil {
		return Sent{}, err
	}
	var out struct {
		ID      string `json:"id"`
		Message struct {
			ThreadID string `json:"threadId"`
		} `json:"message"`
	}
	err = g.do(ctx, http.MethodPost, "/users/me/drafts", nil, map[string]any{"message": gmailOutgoing{Raw: base64.URLEncoding.EncodeToString(raw), ThreadID: thread}}, &out)
	return Sent{ID: out.ID, ThreadID: out.Message.ThreadID}, err
}

func (g *Gmail) Send(ctx context.Context, d Draft) (Sent, error) {
	raw, thread, err := g.compose(ctx, d)
	if err != nil {
		return Sent{}, err
	}
	var out struct {
		ID       string `json:"id"`
		ThreadID string `json:"threadId"`
	}
	err = g.do(ctx, http.MethodPost, "/users/me/messages/send", nil, gmailOutgoing{Raw: base64.URLEncoding.EncodeToString(raw), ThreadID: thread}, &out)
	return Sent{ID: out.ID, ThreadID: out.ThreadID}, err
}

func (g *Gmail) SendDraft(ctx context.Context, draftID string) (Sent, error) {
	var out struct {
		ID       string `json:"id"`
		ThreadID string `json:"threadId"`
	}
	err := g.do(ctx, http.MethodPost, "/users/me/drafts/send", nil, map[string]string{"id": draftID}, &out)
	return Sent{ID: out.ID, ThreadID: out.ThreadID}, err
}

func (g *Gmail) modify(ctx context.Context, ids, add, remove []string) error {
	body := map[string]any{"ids": ids}
	if len(add) > 0 {
		body["addLabelIds"] = add
	}
	if len(remove) > 0 {
		body["removeLabelIds"] = remove
	}
	return g.do(ctx, http.MethodPost, "/users/me/messages/batchModify", nil, body, nil)
}

func (g *Gmail) MarkRead(ctx context.Context, ids []string, read bool) error {
	if read {
		return g.modify(ctx, ids, nil, []string{"UNREAD"})
	}
	return g.modify(ctx, ids, []string{"UNREAD"}, nil)
}

func (g *Gmail) Archive(ctx context.Context, ids []string) ([]string, error) {
	return nil, g.modify(ctx, ids, nil, []string{"INBOX"})
}

func (p gmailPart) header(name string) string {
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

var headerDecoder = mime.WordDecoder{}

func decodeHeader(v string) string {
	if out, err := headerDecoder.DecodeHeader(v); err == nil {
		return out
	}
	return v
}

func (m gmailMessage) message(labelNames map[string]string) Message {
	h := m.Payload.header
	out := Message{
		ID:       m.ID,
		ThreadID: m.ThreadID,
		From:     parseList(h("From")),
		To:       parseList(h("To")),
		Cc:       parseList(h("Cc")),
		Bcc:      parseList(h("Bcc")),
		ReplyTo:  parseList(h("Reply-To")),
		Subject:  decodeHeader(h("Subject")),
		Snippet:  htmlText(m.Snippet),
	}
	if ms, err := strconv.ParseInt(m.InternalDate, 10, 64); err == nil {
		out.Date = time.UnixMilli(ms)
	} else if t, err := mail.ParseDate(h("Date")); err == nil {
		out.Date = t
	}
	if len(out.From) == 0 && h("From") != "" {
		out.From = []Address{{Email: decodeHeader(h("From"))}}
	}
	for _, l := range m.LabelIDs {
		if l == "UNREAD" {
			out.Unread = true
			continue
		}
		if name, ok := labelNames[l]; ok {
			out.Folders = append(out.Folders, name)
		} else {
			out.Folders = append(out.Folders, l)
		}
	}
	var plain, html string
	m.Payload.walk(func(p gmailPart) {
		if p.Filename != "" || p.Body.AttachmentID != "" && !strings.HasPrefix(p.MimeType, "text/") {
			out.Attachments = append(out.Attachments, Attachment{Name: p.Filename, Type: p.MimeType, Size: p.Body.Size, Inline: p.Filename == ""})
			return
		}
		switch p.MimeType {
		case "text/plain":
			if plain == "" {
				plain = decodeBody(p.Body.Data)
			}
		case "text/html":
			if html == "" {
				html = decodeBody(p.Body.Data)
			}
		}
	})
	out.Body = plain
	if out.Body == "" && html != "" {
		out.Body = htmlText(html)
	}
	return out
}

func (p gmailPart) walk(visit func(gmailPart)) {
	if len(p.Parts) == 0 {
		visit(p)
		return
	}
	for _, c := range p.Parts {
		c.walk(visit)
	}
}

func decodeBody(data string) string {
	data = strings.TrimRight(data, "=")
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}
