package appsmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/brand"
	"github.com/Askrike/ent/internal/claudelive"
	"github.com/Askrike/ent/internal/metadata"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	connectWaitLimit     = 10 * time.Minute
	connectedToolsListed = 8
	retryPause           = 5 * time.Second
)

const Instructions = `This server holds the tools of the third-party apps the user connected to ent (Linear, Notion, Sentry, Figma, Jira and others, plus custom apps an admin added). Each app's tools are named <app>_<tool>, such as linear_create_issue; a second account of the same app, connected under a name such as work, has its own tools named <app>_<account>_<tool>, such as gmail_work_search.
When the user asks to connect an app, or a task needs an app whose tools are missing here, call connect_app with the app's name. It shows a Connect card in the user's ent dashboard and waits while they sign in; when it returns connected, the app's tools appear in this server right away, in this same session, so continue the task with them. Never ask the user for API keys or passwords in the chat: connect_app and Settings → Apps handle that.`

var httpClient = &http.Client{Timeout: 11 * time.Minute}

func request(ctx context.Context, method, path string, body, out any) error {
	base, err := metadata.URL()
	if err != nil {
		return err
	}
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e api.Error
		raw, _ := io.ReadAll(resp.Body)
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			e.Error = resp.Status
		}
		return errors.New(e.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type bridge struct {
	server    *mcp.Server
	claudePID int
	env       claudelive.Env
	mu        sync.Mutex
	tools     map[string]string
	version   string
}

func Run() error {
	env := claudelive.DefaultEnv()
	pid := env.ClaudeAncestor(os.Getppid())
	b := &bridge{env: env, claudePID: pid, tools: map[string]string{}}
	b.server = mcp.NewServer(&mcp.Implementation{Name: "apps", Title: "ent apps", Version: "1", Icons: brand.MCPIcons()}, &mcp.ServerOptions{
		Instructions: Instructions,
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: true}},
	})
	b.addConnectTool(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, cancelFirst := context.WithTimeout(ctx, 3*time.Second)
	b.refresh(first, "")
	cancelFirst()
	go b.watch(ctx)
	return b.server.Run(ctx, &mcp.StdioTransport{})
}

func (b *bridge) refresh(ctx context.Context, since string) bool {
	path := "/v1/apps/tools"
	if since != "" {
		path += "?version=" + url.QueryEscape(since)
	}
	var list api.AppToolList
	if err := request(ctx, http.MethodGet, path, nil, &list); err != nil {
		return false
	}
	b.apply(list)
	return true
}

func (b *bridge) watch(ctx context.Context) {
	for ctx.Err() == nil {
		b.mu.Lock()
		since := b.version
		b.mu.Unlock()
		pollCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
		ok := b.refresh(pollCtx, since)
		cancel()
		if !ok {
			select {
			case <-ctx.Done():
			case <-time.After(retryPause):
			}
		}
	}
}

func (b *bridge) apply(list api.AppToolList) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if list.Version == b.version && b.version != "" {
		return
	}
	b.version = list.Version
	next := map[string]string{}
	for _, t := range list.Tools {
		next[t.Name] = string(t.InputSchema) + "\x00" + t.Description + "\x00" + string(t.Annotations)
	}
	var gone []string
	for name, sig := range b.tools {
		if next[name] != sig {
			gone = append(gone, name)
		}
	}
	if len(gone) > 0 {
		b.server.RemoveTools(gone...)
	}
	for _, t := range list.Tools {
		if b.tools[t.Name] == next[t.Name] {
			continue
		}
		b.addAppTool(t)
	}
	b.tools = next
	b.addConnectTool(&list)
}

func (b *bridge) addAppTool(t api.AppTool) {
	tool := &mcp.Tool{Name: t.Name, Title: t.Title, Description: t.Description, InputSchema: json.RawMessage(t.InputSchema)}
	if len(t.Annotations) > 0 {
		var ann mcp.ToolAnnotations
		if json.Unmarshal(t.Annotations, &ann) == nil {
			tool.Annotations = &ann
		}
	}
	name := t.Name
	b.server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var out mcp.CallToolResult
		call := api.AppToolCall{Name: name, Arguments: req.Params.Arguments, ClaudeID: b.env.ClaudeIDOf(b.claudePID)}
		if id, ok := req.Params.Meta["claudecode/toolUseId"].(string); ok {
			call.ToolUseID = id
		}
		if err := request(ctx, http.MethodPost, "/v1/apps/call", call, &out); err != nil {
			return errorResult("ent could not reach the app: " + err.Error()), nil
		}
		return &out, nil
	})
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

func textResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

type connectArgs struct {
	App     string `json:"app"`
	Account string `json:"account"`
	Reason  string `json:"reason"`
}

func (b *bridge) addConnectTool(list *api.AppToolList) {
	desc := "Connect a third-party app (Linear, Notion, Sentry, Jira, Figma, Vercel, Supabase, Stripe, Slack and more, or a custom app an admin added) to the user's ent account, so its tools appear here. " +
		"Call it when the user asks to connect an app, or when a task needs an app whose tools are not in this server. It shows a Connect card in the user's ent dashboard and on their phone and waits up to 10 minutes while they sign in; ent keeps the sign-in, so never ask for keys or passwords. " +
		"When it returns connected, the app's tools are available in this server immediately, in this same session. " +
		"To use several accounts of one app, such as a personal and a work Gmail, call it once more with account set to a short name for the extra one; that account gets its own tools, named <app>_<account>_<tool>. " +
		"For Slack, the card walks the user through every step in the chat itself: setting up the Slack app, adding it to a workspace (or pasting its bot token when it was added from Slack's side) and linking their Slack account, so call connect_app with \"slack\" for any Slack setup or Slack problem instead of sending them to settings. For an admin the card also adds an app ent does not have yet, turns on a turned-off app and takes the OAuth client or shared key an app needs, so call connect_app even when an app is missing or not set up, and never send the user to Settings."
	if list != nil {
		if len(list.Apps) > 0 {
			desc += " Connected when this description was written: " + strings.Join(list.Apps, ", ") + ". Apps connected or disconnected since then are not in that list, so go by the app tools you have."
		}
		if len(list.Errors) > 0 {
			desc += " Problems: " + strings.Join(list.Errors, " ")
		}
	}
	b.server.AddTool(&mcp.Tool{
		Name:        "connect_app",
		Description: desc,
		InputSchema: json.RawMessage(`{"type":"object","properties":{"app":{"type":"string","description":"The app's name or website, such as \"Linear\", \"notion.so\" or \"jira\"."},"account":{"type":"string","description":"Only to connect another account of an app that is already connected, or to reconnect such an account: a short lowercase name for it, such as \"work\" or \"personal\". Leave it out otherwise."},"reason":{"type":"string","description":"One short sentence for the card on why you need it, such as \"to file the bugs from #feedback as Linear issues\"."}},"required":["app"],"additionalProperties":false}`),
	}, b.connect)
}

func (b *bridge) connect(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args connectArgs
	if len(req.Params.Arguments) > 0 {
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return errorResult("invalid arguments: " + err.Error()), nil
		}
	}
	if strings.TrimSpace(args.App) == "" {
		return errorResult("app is required, such as \"linear\""), nil
	}
	in := api.AppConnectCreate{App: args.App, Account: args.Account, Reason: args.Reason, ClaudeID: b.env.ClaudeIDOf(b.claudePID)}
	if id, ok := req.Params.Meta["claudecode/toolUseId"].(string); ok {
		in.ToolUseID = id
	}
	var created api.AppConnectResult
	if err := request(ctx, http.MethodPost, "/v1/apps/requests", in, &created); err != nil {
		return errorResult("ent could not start connecting " + args.App + ": " + err.Error()), nil
	}
	if created.Done || created.Request == nil {
		return textResult(created.Message), nil
	}
	current := *created.Request
	name := current.AppName
	if current.Account != "" {
		name += " (" + current.Account + ")"
	}
	b.progress(ctx, req, 0, fmt.Sprintf("Waiting for the user to connect %s in the ent dashboard: %s", name, current.ConnectURL))
	deadline := time.Now().Add(connectWaitLimit)
	lastError := ""
	step := 1.0
	for time.Now().Before(deadline) {
		var next api.AppRequest
		err := request(ctx, http.MethodGet, "/v1/apps/requests/"+url.PathEscape(current.ID)+"?since="+url.QueryEscape(current.State), nil, &next)
		if ctx.Err() != nil {
			return errorResult("Stopped waiting for " + name + "."), nil
		}
		if err != nil {
			if strings.Contains(err.Error(), "expired") {
				return errorResult(err.Error()), nil
			}
			time.Sleep(retryPause)
			continue
		}
		current = next
		switch current.State {
		case api.AppRequestConnected:
			prefix := api.AppToolPrefix(current.AppID, current.Account)
			b.awaitTools(ctx, prefix)
			return textResult(connectedMessage(name, prefix, b.toolsWithPrefix(prefix))), nil
		case api.AppRequestDeclined:
			return textResult(declinedMessage(name, current.ConnectURL)), nil
		}
		if current.Error != "" && current.Error != lastError {
			lastError = current.Error
			b.progress(ctx, req, step, "Connecting "+name+" failed so far: "+current.Error)
			step++
		}
	}
	return textResult(fmt.Sprintf("The user has not connected %s yet. The Connect card stays in their dashboard; tell them it is waiting (%s) and call connect_app again later.", name, current.ConnectURL)), nil
}

func (b *bridge) toolsWithPrefix(prefix string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var names []string
	for name := range b.tools {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func declinedMessage(name, connectURL string) string {
	msg := "The user declined connecting " + name + ". Do not ask again unless they bring it up; carry on without it if you can."
	u, err := url.Parse(connectURL)
	if err != nil || u.Path != "/admin/apps" {
		return msg
	}
	page := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}
	id := u.Query().Get("connect")
	if id == "" {
		return msg + " ent has no app called " + name + " yet, so connecting it later starts with an admin adding it as a custom app with its MCP server URL in Admin → Apps (" + page.String() + ")."
	}
	page.RawQuery = url.Values{"connect": {id}}.Encode()
	return msg + " " + name + " is turned off or not set up on this ent server, so connecting it later starts with an admin turning it on in Admin → Apps (" + page.String() + "), not in Settings → Apps."
}

func connectedMessage(name, prefix string, tools []string) string {
	if len(tools) == 0 {
		return fmt.Sprintf("%s is connected. Its tools are now in this server as mcp__apps__%s*; continue the task with them.", name, prefix)
	}
	if len(tools) > connectedToolsListed {
		tools = tools[:connectedToolsListed]
	}
	full := make([]string, len(tools))
	for i, t := range tools {
		full[i] = "mcp__apps__" + t
	}
	return fmt.Sprintf("%s is connected. Its tools are in this server now, such as %s. If they are not loaded in this session, load them with ToolSearch (select:%s), then continue the task with them.", name, strings.Join(full, ", "), strings.Join(full, ","))
}

func (b *bridge) awaitTools(ctx context.Context, prefix string) {
	for i := 0; i < 20; i++ {
		b.mu.Lock()
		since := b.version
		found := false
		for name := range b.tools {
			if strings.HasPrefix(name, prefix) {
				found = true
			}
		}
		b.mu.Unlock()
		if found {
			return
		}
		pollCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		b.refresh(pollCtx, since)
		cancel()
	}
}

func (b *bridge) progress(ctx context.Context, req *mcp.CallToolRequest, step float64, message string) {
	token := req.Params.GetProgressToken()
	if token == nil {
		return
	}
	req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: step, Message: message})
}
