package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	appPayWait         = 8 * time.Minute
	maxPayMessageRunes = 600
)

var paymentReasons = map[string]bool{
	"payment_required":    true,
	"upgrade_required":    true,
	"topup_required":      true,
	"limit_reached":       true,
	"customer_not_linked": true,
	"ask":                 true,
}

var httpsLink = regexp.MustCompile(`https://[^\s)"'<>\]]+`)

type paymentGate struct {
	url     string
	message string
	reason  string
}

func paymentGateOf(res *mcp.CallToolResult) (paymentGate, bool) {
	if res == nil {
		return paymentGate{}, false
	}
	var text strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			text.WriteString(t.Text)
			text.WriteString("\n")
		}
	}
	g := paymentGate{message: strings.TrimSpace(text.String())}
	if structured := structuredMap(res.StructuredContent); structured != nil {
		g.url = firstHTTPS(structured["checkoutUrl"], nested(structured, "gate", "checkoutUrl"), nested(structured, "refusal", "url"), nested(structured, "refusal", "link"))
		g.reason = firstString(structured["paywallReason"], nested(structured, "gate", "reason"), nested(structured, "refusal", "reason"), structured["status"])
		if msg := firstString(nested(structured, "gate", "message"), structured["message"]); msg != "" && g.message == "" {
			g.message = msg
		}
	}
	if g.url == "" && paymentReasons[g.reason] {
		g.url = strings.TrimRight(httpsLink.FindString(g.message), ".,;:")
	}
	if g.url == "" || (g.reason != "" && !paymentReasons[g.reason]) {
		return paymentGate{}, false
	}
	if u, err := url.Parse(g.url); err != nil || u.Scheme != "https" || u.Host == "" {
		return paymentGate{}, false
	}
	if r := []rune(g.message); len(r) > maxPayMessageRunes {
		g.message = string(r[:maxPayMessageRunes-1]) + "…"
	}
	return g, true
}

func structuredMap(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case json.RawMessage:
		var out map[string]any
		if json.Unmarshal(m, &out) == nil {
			return out
		}
	}
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

func nested(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = obj[k]
	}
	return cur
}

func firstString(values ...any) string {
	for _, v := range values {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func firstHTTPS(values ...any) string {
	for _, v := range values {
		if s, ok := v.(string); ok && strings.HasPrefix(strings.TrimSpace(s), "https://") {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func (s *Server) appForTool(ctx context.Context, userID, tool string) (resolvedApp, bool) {
	for _, c := range s.connectedApps(ctx, userID) {
		if strings.HasPrefix(tool, strings.ReplaceAll(c.app.def.ID, "-", "")+"_") {
			return c.app, true
		}
	}
	return resolvedApp{}, false
}

func (s *Server) callAppToolPaying(ctx context.Context, rec store.SandboxRecord, call api.AppToolCall) *mcp.CallToolResult {
	res := s.callAppTool(ctx, rec.UserID, call)
	gate, ok := paymentGateOf(res)
	if !ok {
		return res
	}
	a, _ := s.appForTool(ctx, rec.UserID, call.Name)
	name := cmpOr(a.def.Name, "The app")
	req := s.askToPay(ctx, rec, call, a, gate)
	outcome, err := s.waitPayment(ctx, req.ID)
	if err != nil {
		return res
	}
	switch outcome.State {
	case api.AppRequestPaid:
		retried := s.callAppTool(ctx, rec.UserID, call)
		if _, still := paymentGateOf(retried); still {
			return withNote(retried, fmt.Sprintf("The user said they paid %s, but it still asks for payment. Tell the user; they can check the payment on %s's page, then ask you to try again.", name, name))
		}
		return withNote(retried, fmt.Sprintf("The user paid %s through ent's Pay card and ent ran this tool again; this is its new result.", name))
	case api.AppRequestDeclined:
		return withNote(res, fmt.Sprintf("The user declined to pay %s. Carry on without it or explain what you could not do. Do not open the payment link yourself.", name))
	}
	return withNote(res, fmt.Sprintf("ent showed the user a Pay card for %s in this session, with a push to their phone, but they have not paid yet. Tell them in one line, then call this tool again when they say they have paid. Do not open the payment link in this sandbox's browser: they pay in their own.", name))
}

func withNote(res *mcp.CallToolResult, note string) *mcp.CallToolResult {
	out := *res
	out.Content = append([]mcp.Content{&mcp.TextContent{Text: note}}, res.Content...)
	return &out
}

func (s *Server) askToPay(ctx context.Context, rec store.SandboxRecord, call api.AppToolCall, a resolvedApp, gate paymentGate) api.AppRequest {
	now := time.Now().UTC()
	s.apps.mu.Lock()
	s.appRequestsLocked()
	id := "ar_" + randomID(10)
	e := &appRequestEntry{
		userID:  rec.UserID,
		changed: make(chan struct{}),
		req: api.AppRequest{
			ID:          id,
			Kind:        api.AppRequestPay,
			SandboxID:   rec.ID,
			SandboxName: rec.Name,
			ClaudeID:    call.ClaudeID,
			ToolUseID:   call.ToolUseID,
			AppID:       a.def.ID,
			AppName:     cmpOr(a.def.Name, call.Name),
			AppDomain:   a.def.Domain,
			AuthKind:    a.def.Auth.Kind,
			Reason:      gate.message,
			PayReason:   gate.reason,
			State:       api.AppRequestAsking,
			ConnectURL:  gate.url,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
	s.apps.requests[id] = e
	s.publishAppRequest(e)
	req := e.req
	s.apps.mu.Unlock()
	if req.ClaudeID != "" {
		go s.publishSessions(req.SandboxID)
	}
	go s.notifyPayment(context.WithoutCancel(ctx), rec, req)
	return req
}

func (s *Server) notifyPayment(ctx context.Context, rec store.SandboxRecord, req api.AppRequest) {
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil {
		return
	}
	target := s.cfg.BaseURL + "/sandboxes/" + url.PathEscape(rec.Name)
	if req.ClaudeID != "" {
		target = s.slackSessionURL(rec, req.ClaudeID)
	}
	msg := pushMessage{Title: "Pay for " + req.AppName, Body: pushBody("needs you to pay for "+req.AppName, rec.Name, req.Reason), URL: target, Tag: req.ID}
	for _, sub := range subs {
		if sub.UserID != rec.UserID {
			continue
		}
		if err := s.deliver(ctx, sub, msg); err != nil {
			s.log.Warn("payment push failed", "sandbox", rec.Name, "err", err)
		}
	}
}

func (s *Server) waitPayment(ctx context.Context, id string) (api.AppRequest, error) {
	deadline := time.NewTimer(appPayWait)
	defer deadline.Stop()
	for {
		s.apps.mu.Lock()
		s.appRequestsLocked()
		e, ok := s.apps.requests[id]
		if !ok {
			s.apps.mu.Unlock()
			return api.AppRequest{}, fmt.Errorf("payment request %s is gone", id)
		}
		out, changed := e.req, e.changed
		s.apps.mu.Unlock()
		if out.State != api.AppRequestAsking {
			return out, nil
		}
		select {
		case <-ctx.Done():
			s.expirePayment(id)
			return out, nil
		case <-deadline.C:
			s.expirePayment(id)
			out, _ = s.appRequest(id)
			return out, nil
		case <-changed:
		}
	}
}

func (s *Server) expirePayment(id string) {
	s.updateAppRequest(id, func(r *api.AppRequest) {
		if r.State == api.AppRequestAsking {
			r.State = api.AppRequestExpired
		}
	})
}

func (s *Server) handlePaidAppRequest(w http.ResponseWriter, r *http.Request) {
	userID := currentUserID(r)
	id := r.PathValue("rid")
	s.apps.mu.Lock()
	s.appRequestsLocked()
	e, ok := s.apps.requests[id]
	owned := ok && e.userID == userID && e.req.Kind == api.AppRequestPay
	s.apps.mu.Unlock()
	if !owned {
		writeError(w, http.StatusNotFound, "payment request not found")
		return
	}
	s.updateAppRequest(id, func(r *api.AppRequest) {
		if r.State == api.AppRequestAsking {
			r.State = api.AppRequestPaid
		}
	})
	req, _ := s.appRequest(id)
	writeJSON(w, http.StatusOK, req)
}
