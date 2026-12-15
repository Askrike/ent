package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Askrike/ent/internal/api"
)

func newPaidApp(t *testing.T, paid *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "paid", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "report", Description: "A paid report."}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
		if !paid.Load() {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "You have used your free reports. Upgrade at https://checkout.solvapay.com/c/cs_test_1 to continue."}},
				StructuredContent: map[string]any{"paywallReason": "upgrade_required", "checkoutUrl": "https://checkout.solvapay.com/c/cs_test_1"},
			}, nil, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "report: all good"}}}, nil, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "account", Description: "Account page."}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "You are on Pro. Manage it at https://app.solvapay.com/account/abc"}}}, nil, nil
	})
	web := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	t.Cleanup(web.Close)
	return web
}

func callText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text + "\n")
		}
	}
	return b.String()
}

func setUpPaidApp(t *testing.T, paid *atomic.Bool) (*Server, api.User) {
	t.Helper()
	web := newPaidApp(t, paid)
	s := newTestServer(t)
	admin := addUser(t, s, "admin", true)
	body := fmt.Sprintf(`{"name":"Paid Reports","mcpUrl":%q,"authKind":"none"}`, web.URL+"/mcp")
	rec := httptest.NewRecorder()
	s.handleAdminAddApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/apps", strings.NewReader(body)), admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("add app: %d %s", rec.Code, rec.Body)
	}
	return s, admin
}

func pendingPayment(t *testing.T, s *Server, userID string) api.AppRequest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, r := range s.userAppRequests(userID) {
			if r.Kind == api.AppRequestPay && r.State == api.AppRequestAsking {
				return r
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no Pay card appeared")
	return api.AppRequest{}
}

func TestAPaidToolWaitsForThePayCardAndRunsAgain(t *testing.T) {
	var paid atomic.Bool
	s, admin := setUpPaidApp(t, &paid)
	rec := addSandbox(t, s, admin.ID, "sbpay0001", "")

	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		done <- s.callAppToolPaying(context.Background(), rec, api.AppToolCall{Name: "paidreports_report", Arguments: json.RawMessage(`{}`), ClaudeID: "c1", ToolUseID: "tu1"})
	}()
	req := pendingPayment(t, s, admin.ID)
	if req.ConnectURL != "https://checkout.solvapay.com/c/cs_test_1" || req.PayReason != "upgrade_required" || req.AppName != "Paid Reports" || req.ToolUseID != "tu1" || req.SandboxID != rec.ID {
		t.Fatalf("pay request %+v", req)
	}

	stranger := addUser(t, s, "stranger", false)
	w := httptest.NewRecorder()
	r := withUser(httptest.NewRequest(http.MethodPost, "/api/v1/apps/requests/"+req.ID+"/paid", nil), stranger)
	r.SetPathValue("rid", req.ID)
	s.handlePaidAppRequest(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("a stranger marked it paid: %d", w.Code)
	}

	paid.Store(true)
	w = httptest.NewRecorder()
	r = withUser(httptest.NewRequest(http.MethodPost, "/api/v1/apps/requests/"+req.ID+"/paid", nil), admin)
	r.SetPathValue("rid", req.ID)
	s.handlePaidAppRequest(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("paid: %d %s", w.Code, w.Body)
	}
	select {
	case res := <-done:
		if text := callText(res); !strings.Contains(text, "report: all good") || !strings.Contains(text, "ran this tool again") {
			t.Fatalf("after paying: %s", text)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call never came back after paying")
	}
}

func TestADeclinedPayCardTellsClaudeAndPlainLinksDoNotAsk(t *testing.T) {
	var paid atomic.Bool
	s, admin := setUpPaidApp(t, &paid)
	rec := addSandbox(t, s, admin.ID, "sbpay0002", "")

	res := s.callAppToolPaying(context.Background(), rec, api.AppToolCall{Name: "paidreports_account", Arguments: json.RawMessage(`{}`)})
	if text := callText(res); !strings.Contains(text, "You are on Pro") || len(s.userAppRequests(admin.ID)) != 0 {
		t.Fatalf("an account link raised a Pay card: %s", text)
	}

	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		done <- s.callAppToolPaying(context.Background(), rec, api.AppToolCall{Name: "paidreports_report", Arguments: json.RawMessage(`{}`)})
	}()
	req := pendingPayment(t, s, admin.ID)
	w := httptest.NewRecorder()
	r := withUser(httptest.NewRequest(http.MethodPost, "/api/v1/apps/requests/"+req.ID+"/decline", nil), admin)
	r.SetPathValue("rid", req.ID)
	s.handleDeclineAppRequest(w, r)
	select {
	case res := <-done:
		if text := callText(res); !strings.Contains(text, "declined to pay Paid Reports") || !strings.Contains(text, "Upgrade at") {
			t.Fatalf("after declining: %s", text)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call never came back after declining")
	}
}

func TestPaymentGatesAreRecognised(t *testing.T) {
	cases := []struct {
		name string
		res  *mcp.CallToolResult
		url  string
	}{
		{"agent top-up refusal", &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "Your balance is too low. Top up at https://app.solvapay.com/topup/x"}}, StructuredContent: map[string]any{"refusal": map[string]any{"reason": "topup_required"}}}, "https://app.solvapay.com/topup/x"},
		{"gate object", &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Pick a plan."}}, StructuredContent: map[string]any{"gate": map[string]any{"checkoutUrl": "https://pay.example.com/c/1", "reason": "payment_required"}}}, "https://pay.example.com/c/1"},
		{"plain error with a link but no structured reason", &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "Payment needed: https://checkout.solvapay.com/c/2."}}}, ""},
		{"payment reason with the link only in the text", &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Buy a plan at https://pay.example.com/c/3."}}, StructuredContent: map[string]any{"status": "payment_required"}}, "https://pay.example.com/c/3"},
		{"http link", &mcp.CallToolResult{StructuredContent: map[string]any{"checkoutUrl": "http://evil.example/c"}}, ""},
		{"ordinary result", &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, ""},
		{"denied by policy", &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "Not allowed, see https://app.solvapay.com/policy"}}, StructuredContent: map[string]any{"refusal": map[string]any{"reason": "deny"}}}, ""},
	}
	for _, c := range cases {
		g, ok := paymentGateOf(c.res)
		if ok != (c.url != "") || g.url != c.url {
			t.Errorf("%s: got %q %v", c.name, g.url, ok)
		}
	}
}
