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

func (s *Server) probeMailApp(ctx context.Context, a resolvedApp, c credential) (probeResult, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appConnectLimit)
	defer cancel()
	client := &http.Client{Transport: &authTransport{base: http.DefaultTransport, fixed: &c}}
	address, err := mailProvider(a, client).Account(ctx)
	if err != nil {
		return probeResult{}, err
	}
	return probeResult{tools: len(mailAppTools(a)), identity: address}, nil
}

func (s *Server) callMailTool(ctx context.Context, userID string, c connectedApp, call api.AppToolCall) (*mcp.CallToolResult, bool) {
	a := c.app
	fail := func(msg string) *mcp.CallToolResult {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
	}
	for _, t := range mailAppTools(a) {
		if exposedToolName(a.def.ID, c.account(), t.Name) != call.Name {
			continue
		}
		var args mailbox.Args
		if len(call.Arguments) > 0 && string(call.Arguments) != "null" {
			if err := json.Unmarshal(call.Arguments, &args); err != nil {
				return fail("arguments must be a JSON object: " + err.Error()), true
			}
		}
		client := &http.Client{Transport: &authTransport{base: http.DefaultTransport, cred: func(ctx context.Context, force bool) (credential, error) {
			return s.appCredential(context.WithoutCancel(ctx), userID, a, c.account(), force)
		}}}
		cctx, cancel := context.WithTimeout(ctx, appCallLimit)
		defer cancel()
		text, err := mailbox.Run(cctx, mailProvider(a, client), t.Name, args)
		if err != nil {
			var apiErr *mailbox.APIError
			if errors.Is(err, errNeedsReconnect) || errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
				return fail(fmt.Sprintf("%s needs to be connected again. Call %s, then try again.", c.label(), c.reconnectHint())), true
			}
			return fail(fmt.Sprintf("%s %s failed: %v", c.label(), t.Name, err)), true
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, true
	}
	return nil, false
}
