package mailbox

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Outlook struct {
	api
}

func NewOutlook(base string, client *http.Client) *Outlook {
	return &Outlook{api{base: base, client: client}}
}

func (o *Outlook) Name() string { return "Outlook" }

const (
	outlookListFields = "id,conversationId,subject,from,toRecipients,receivedDateTime,isRead,bodyPreview,hasAttachments"
	outlookFullFields = "id,conversationId,subject,from,toRecipients,ccRecipients,bccRecipients,replyTo,receivedDateTime,isRead,body,hasAttachments"
)

var plainTextBodies = map[string]string{"Prefer": `outlook.body-content-type="text"`}

type graphRecipient struct {
	EmailAddress struct {
		Name    string `json:"name,omitempty"`
		Address string `json:"address"`
	} `json:"emailAddress"`
}

type graphMessage struct {
	ID               string           `json:"id"`
	ConversationID   string           `json:"conversationId"`
	Subject          string           `json:"subject"`
	From             *graphRecipient  `json:"from"`
	To               []graphRecipient `json:"toRecipients"`
	Cc               []graphRecipient `json:"ccRecipients"`
	Bcc              []graphRecipient `json:"bccRecipients"`
	ReplyTo          []graphRecipient `json:"replyTo"`
	ReceivedDateTime time.Time        `json:"receivedDateTime"`
	IsRead           bool             `json:"isRead"`
	BodyPreview      string           `json:"bodyPreview"`
	HasAttachments   bool             `json:"hasAttachments"`
	Body             *struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	} `json:"body"`
}

func (o *Outlook) Account(ctx context.Context) (string, error) {
	var out struct {
		Mail              string `json:"mail"`
		UserPrincipalName string `json:"userPrincipalName"`
	}
	if err := o.do(ctx, http.MethodGet, "/me?$select=mail,userPrincipalName", nil, nil, &out); err != nil {
		return "", err
	}
	if out.Mail != "" {
		return out.Mail, nil
	}
	return out.UserPrincipalName, nil
}

func (o *Outlook) messagesPath(folder string) string {
	if folder == "" {
		return "/me/messages"
	}
	return "/me/mailFolders/" + url.PathEscape(folder) + "/messages"
}

func (o *Outlook) folderID(ctx context.Context, folder string) (string, error) {
	switch strings.ToLower(folder) {
	case "", "inbox", "drafts", "sentitems", "deleteditems", "archive", "junkemail", "outbox":
		return strings.ToLower(folder), nil
	}
	folders, err := o.Folders(ctx)
	if err != nil {
		return "", err
	}
	for _, f := range folders {
		if f.ID == folder || strings.EqualFold(f.Name, folder) {
			return f.ID, nil
		}
	}
	return "", fmt.Errorf("there is no Outlook folder called %q; list_folders shows them", folder)
}

func (o *Outlook) Search(ctx context.Context, q Query) ([]Message, error) {
	folder, err := o.folderID(ctx, q.Folder)
	if err != nil {
		return nil, err
	}
	v := url.Values{"$top": {strconv.Itoa(q.Max)}, "$select": {outlookListFields}}
	if q.Text != "" {
		v.Set("$search", `"`+strings.ReplaceAll(q.Text, `"`, `'`)+`"`)
	} else {
		v.Set("$orderby", "receivedDateTime desc")
	}
	var out struct {
		Value []graphMessage `json:"value"`
	}
	if err := o.do(ctx, http.MethodGet, o.messagesPath(folder)+"?"+v.Encode(), nil, nil, &out); err != nil {
		return nil, err
	}
	msgs := make([]Message, len(out.Value))
	for i, m := range out.Value {
		msgs[i] = m.message()
	}
	return msgs, nil
}

func (o *Outlook) Message(ctx context.Context, id string) (Message, error) {
	var raw graphMessage
	if err := o.do(ctx, http.MethodGet, "/me/messages/"+url.PathEscape(id)+"?$select="+outlookFullFields, plainTextBodies, nil, &raw); err != nil {
		return Message{}, err
	}
	m := raw.message()
	if raw.HasAttachments {
		var files struct {
			Value []struct {
				Name        string `json:"name"`
				ContentType string `json:"contentType"`
				Size        int64  `json:"size"`
				IsInline    bool   `json:"isInline"`
			} `json:"value"`
		}
		if err := o.do(ctx, http.MethodGet, "/me/messages/"+url.PathEscape(id)+"/attachments?$select=name,contentType,size,isInline", nil, nil, &files); err == nil {
			for _, f := range files.Value {
				m.Attachments = append(m.Attachments, Attachment{Name: f.Name, Type: f.ContentType, Size: f.Size, Inline: f.IsInline})
			}
		}
	}
	return m, nil
}

func (o *Outlook) Thread(ctx context.Context, id string) ([]Message, error) {
	v := url.Values{
		"$filter": {"conversationId eq '" + strings.ReplaceAll(id, "'", "''") + "'"},
		"$select": {outlookFullFields},
		"$top":    {"50"},
	}
	var out struct {
		Value []graphMessage `json:"value"`
	}
	if err := o.do(ctx, http.MethodGet, "/me/messages?"+v.Encode(), plainTextBodies, nil, &out); err != nil {
		return nil, err
	}
	msgs := make([]Message, len(out.Value))
	for i, m := range out.Value {
		msgs[i] = m.message()
	}
	return msgs, nil
}

func (o *Outlook) Folders(ctx context.Context) ([]Folder, error) {
	var out struct {
		Value []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
			Unread      int    `json:"unreadItemCount"`
			Total       int    `json:"totalItemCount"`
		} `json:"value"`
	}
	if err := o.do(ctx, http.MethodGet, "/me/mailFolders?$top=100&$select=id,displayName,unreadItemCount,totalItemCount", nil, nil, &out); err != nil {
		return nil, err
	}
	folders := make([]Folder, len(out.Value))
	for i, f := range out.Value {
		folders[i] = Folder{ID: f.ID, Name: f.DisplayName, Unread: f.Unread, Total: f.Total}
	}
	return folders, nil
}

func recipients(list []Address) []graphRecipient {
	out := make([]graphRecipient, len(list))
	for i, a := range list {
		out[i].EmailAddress.Name = a.Name
		out[i].EmailAddress.Address = a.Email
	}
	return out
}

func (d Draft) graphMessage() map[string]any {
	m := map[string]any{}
	if len(d.To) > 0 {
		m["toRecipients"] = recipients(d.To)
	}
	if len(d.Cc) > 0 {
		m["ccRecipients"] = recipients(d.Cc)
	}
	if len(d.Bcc) > 0 {
		m["bccRecipients"] = recipients(d.Bcc)
	}
	if d.Subject != "" {
		m["subject"] = d.Subject
	}
	return m
}

func (d Draft) replyAction(draft bool) string {
	action := "reply"
	if d.ReplyAll {
		action = "replyAll"
	}
	if draft {
		return "create" + strings.ToUpper(action[:1]) + action[1:]
	}
	return action
}

func (o *Outlook) CreateDraft(ctx context.Context, d Draft) (Sent, error) {
	var out graphMessage
	if d.ReplyToID != "" {
		body := map[string]any{"comment": d.Body}
		if m := d.graphMessage(); len(m) > 0 {
			body["message"] = m
		}
		err := o.do(ctx, http.MethodPost, "/me/messages/"+url.PathEscape(d.ReplyToID)+"/"+d.replyAction(true), nil, body, &out)
		return Sent{ID: out.ID, ThreadID: out.ConversationID}, err
	}
	m := d.graphMessage()
	m["body"] = map[string]string{"contentType": "Text", "content": d.Body}
	err := o.do(ctx, http.MethodPost, "/me/messages", nil, m, &out)
	return Sent{ID: out.ID, ThreadID: out.ConversationID}, err
}

func (o *Outlook) Send(ctx context.Context, d Draft) (Sent, error) {
	if d.ReplyToID != "" {
		body := map[string]any{"comment": d.Body}
		if m := d.graphMessage(); len(m) > 0 {
			body["message"] = m
		}
		return Sent{}, o.do(ctx, http.MethodPost, "/me/messages/"+url.PathEscape(d.ReplyToID)+"/"+d.replyAction(false), nil, body, nil)
	}
	m := d.graphMessage()
	m["body"] = map[string]string{"contentType": "Text", "content": d.Body}
	return Sent{}, o.do(ctx, http.MethodPost, "/me/sendMail", nil, map[string]any{"message": m, "saveToSentItems": true}, nil)
}

func (o *Outlook) SendDraft(ctx context.Context, draftID string) (Sent, error) {
	return Sent{}, o.do(ctx, http.MethodPost, "/me/messages/"+url.PathEscape(draftID)+"/send", nil, nil, nil)
}

func (o *Outlook) MarkRead(ctx context.Context, ids []string, read bool) error {
	for _, id := range ids {
		if err := o.do(ctx, http.MethodPatch, "/me/messages/"+url.PathEscape(id), nil, map[string]bool{"isRead": read}, nil); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
	}
	return nil
}

func (o *Outlook) Archive(ctx context.Context, ids []string) ([]string, error) {
	var moved []string
	for _, id := range ids {
		var out graphMessage
		if err := o.do(ctx, http.MethodPost, "/me/messages/"+url.PathEscape(id)+"/move", nil, map[string]string{"destinationId": "archive"}, &out); err != nil {
			return moved, fmt.Errorf("%s: %w", id, err)
		}
		moved = append(moved, out.ID)
	}
	return moved, nil
}

func addressesOf(list []graphRecipient) []Address {
	var out []Address
	for _, r := range list {
		if r.EmailAddress.Address != "" || r.EmailAddress.Name != "" {
			out = append(out, Address{Name: r.EmailAddress.Name, Email: r.EmailAddress.Address})
		}
	}
	return out
}

func (m graphMessage) message() Message {
	out := Message{
		ID:       m.ID,
		ThreadID: m.ConversationID,
		Date:     m.ReceivedDateTime,
		To:       addressesOf(m.To),
		Cc:       addressesOf(m.Cc),
		Bcc:      addressesOf(m.Bcc),
		ReplyTo:  addressesOf(m.ReplyTo),
		Subject:  m.Subject,
		Snippet:  m.BodyPreview,
		Unread:   !m.IsRead,
		HasFiles: m.HasAttachments,
	}
	if m.From != nil {
		out.From = addressesOf([]graphRecipient{*m.From})
	}
	if m.Body != nil {
		out.Body = m.Body.Content
		if strings.EqualFold(m.Body.ContentType, "html") {
			out.Body = htmlText(m.Body.Content)
		}
	}
	return out
}
