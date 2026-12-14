package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/apps"
	"github.com/Askrike/ent/internal/mailbox"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func mailProvider(a resolvedApp, client *http.Client) mailbox.Provider {
	if a.def.Native == apps.NativeOutlook {
		return mailbox.NewOutlook(a.def.MCPURL, client)
	}
	return mailbox.NewGmail(a.def.MCPURL, client)
}

func mailAppTools(a resolvedApp) []*mcp.Tool {
	openWorld := true
	var out []*mcp.Tool
	for _, t := range mailbox.Tools(mailProvider(a, nil)) {
		destructive := t.Destructive
		out = append(out, &mcp.Tool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: t.Schema,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: t.ReadOnly, DestructiveHint: &destructive, IdempotentHint: t.ReadOnly, OpenWorldHint: &openWorld},
		})
	}
	return out
}

func (s *Server) probeMailApp(ctx context.Context, a resolvedApp, c credential) (int, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appConnectLimit)
	defer cancel()
	client := &http.Client{Transport: &authTransport{base: http.DefaultTransport, fixed: &c}}
	if _, err := mailProvider(a, client).Account(ctx); err != nil {
		return 0, err
	}
	return len(mailAppTools(a)), nil
}

func (s *Server) callMailTool(ctx context.Context, userID string, a resolvedApp, call api.AppToolCall) (*mcp.CallToolResult, bool) {
	fail := func(msg string) *mcp.CallToolResult {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
	}
	for _, t := range mailAppTools(a) {
		if exposedToolName(a.def.ID, t.Name) != call.Name {
			continue
		}
		var args mailbox.Args
		if len(call.Arguments) > 0 && string(call.Arguments) != "null" {
			if err := json.Unmarshal(call.Arguments, &args); err != nil {
				return fail("arguments must be a JSON object: " + err.Error()), true
			}
		}
		client := &http.Client{Transport: &authTransport{base: http.DefaultTransport, cred: func(ctx context.Context, force bool) (credential, error) {
			return s.appCredential(context.WithoutCancel(ctx), userID, a, force)
		}}}
		cctx, cancel := context.WithTimeout(ctx, appCallLimit)
		defer cancel()
		text, err := mailbox.Run(cctx, mailProvider(a, client), t.Name, args)
		if err != nil {
			var apiErr *mailbox.APIError
			if errors.Is(err, errNeedsReconnect) || errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
				return fail(fmt.Sprintf("%s needs to be connected again. Call connect_app with app %q, then try again.", a.def.Name, a.def.ID)), true
			}
			return fail(fmt.Sprintf("%s %s failed: %v", a.def.Name, t.Name, err)), true
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, true
	}
	return nil, false
}
