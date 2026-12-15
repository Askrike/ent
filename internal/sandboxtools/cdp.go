package sandboxtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

type cdpConn struct {
	ws      *websocket.Conn
	next    atomic.Int64
	mu      sync.Mutex
	pending map[int64]chan cdpReply
	closed  chan struct{}
}

type cdpReply struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func chromeAddress() string {
	if addr := os.Getenv("ENT_CHROME_CDP"); addr != "" {
		return addr
	}
	return fmt.Sprintf("127.0.0.1:%d", ChromeDebugPort)
}

func chromeVersion(ctx context.Context) (map[string]any, error) {
	if os.Getenv("ENT_CHROME_CDP") == "" {
		if err := ensureChrome(); err != nil {
			return nil, err
		}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+chromeAddress()+"/json/version", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach Chrome: %w", err)
	}
	defer res.Body.Close()
	info := map[string]any{}
	if err := json.NewDecoder(res.Body).Decode(&info); err != nil {
		return nil, errors.New("Chrome did not report its debugger address")
	}
	if ws, _ := info["webSocketDebuggerUrl"].(string); ws == "" {
		return nil, errors.New("Chrome did not report its debugger address")
	}
	return info, nil
}

func dialBrowser(ctx context.Context) (*cdpConn, error) {
	info, err := chromeVersion(ctx)
	if err != nil {
		return nil, err
	}
	ws, _, err := websocket.Dial(ctx, info["webSocketDebuggerUrl"].(string), nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(64 << 20)
	c := &cdpConn{ws: ws, pending: map[int64]chan cdpReply{}, closed: make(chan struct{})}
	go c.read()
	return c, nil
}

func (c *cdpConn) read() {
	defer close(c.closed)
	for {
		_, data, err := c.ws.Read(context.Background())
		if err != nil {
			return
		}
		var msg struct {
			ID int64 `json:"id"`
			cdpReply
		}
		if json.Unmarshal(data, &msg) != nil || msg.ID == 0 {
			continue
		}
		c.mu.Lock()
		ch := c.pending[msg.ID]
		delete(c.pending, msg.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- msg.cdpReply
		}
	}
}

func (c *cdpConn) Close() {
	c.ws.Close(websocket.StatusNormalClosure, "")
}

func (c *cdpConn) call(ctx context.Context, session, method string, params, out any) error {
	id := c.next.Add(1)
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	ch := make(chan cdpReply, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	b, _ := json.Marshal(msg)
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	select {
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", method, ctx.Err())
	case <-c.closed:
		return errors.New("Chrome closed the debugging connection")
	case r := <-ch:
		if r.Error != nil {
			return fmt.Errorf("%s: %s", method, r.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	}
}

type cdpTarget struct {
	TargetID         string `json:"targetId"`
	Type             string `json:"type"`
	URL              string `json:"url"`
	BrowserContextID string `json:"browserContextId"`
}

func (c *cdpConn) pages(ctx context.Context) ([]cdpTarget, error) {
	var out struct {
		TargetInfos []cdpTarget `json:"targetInfos"`
	}
	if err := c.call(ctx, "", "Target.getTargets", nil, &out); err != nil {
		return nil, err
	}
	var pages []cdpTarget
	for _, t := range out.TargetInfos {
		if t.Type == "page" {
			pages = append(pages, t)
		}
	}
	return pages, nil
}

func (c *cdpConn) attach(ctx context.Context, targetID string) (string, error) {
	var out struct {
		SessionID string `json:"sessionId"`
	}
	err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, &out)
	return out.SessionID, err
}

func (c *cdpConn) openWindow(ctx context.Context, url string, bounds windowBounds) (string, windowBounds, error) {
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": url, "newWindow": true}, &created); err != nil {
		return "", windowBounds{}, err
	}
	placed, err := c.placeWindow(ctx, created.TargetID, bounds)
	return created.TargetID, placed, err
}

type windowBounds struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (c *cdpConn) placeWindow(ctx context.Context, targetID string, bounds windowBounds) (windowBounds, error) {
	var win struct {
		WindowID int          `json:"windowId"`
		Bounds   windowBounds `json:"bounds"`
	}
	if err := c.call(ctx, "", "Browser.getWindowForTarget", map[string]any{"targetId": targetID}, &win); err != nil {
		return windowBounds{}, err
	}
	c.call(ctx, "", "Browser.setWindowBounds", map[string]any{"windowId": win.WindowID, "bounds": map[string]any{"windowState": "normal"}}, nil)
	if err := c.call(ctx, "", "Browser.setWindowBounds", map[string]any{"windowId": win.WindowID, "bounds": bounds}, nil); err != nil {
		return windowBounds{}, err
	}
	time.Sleep(300 * time.Millisecond)
	if err := c.call(ctx, "", "Browser.getWindowForTarget", map[string]any{"targetId": targetID}, &win); err != nil {
		return windowBounds{}, err
	}
	c.call(ctx, "", "Target.activateTarget", map[string]any{"targetId": targetID}, nil)
	return win.Bounds, nil
}

type cdpCookie struct {
	Name   string  `json:"name"`
	Value  string  `json:"value"`
	Domain string  `json:"domain"`
	Expiry float64 `json:"expires"`
}

func (c *cdpConn) cookies(ctx context.Context) ([]cdpCookie, error) {
	var out struct {
		Cookies []cdpCookie `json:"cookies"`
	}
	err := c.call(ctx, "", "Storage.getCookies", nil, &out)
	return out.Cookies, err
}

func (c *cdpConn) setCookies(ctx context.Context, cookies any) error {
	return c.call(ctx, "", "Storage.setCookies", map[string]any{"cookies": cookies}, nil)
}

func (c *cdpConn) otherContexts(ctx context.Context) ([]string, error) {
	var out struct {
		BrowserContextIDs []string `json:"browserContextIds"`
	}
	err := c.call(ctx, "", "Target.getBrowserContexts", nil, &out)
	return out.BrowserContextIDs, err
}

func (c *cdpConn) siteCookies(ctx context.Context, domains []string) []map[string]any {
	var out struct {
		Cookies []map[string]any `json:"cookies"`
	}
	if c.call(ctx, "", "Storage.getCookies", nil, &out) != nil {
		return nil
	}
	var site []map[string]any
	for _, cookie := range out.Cookies {
		if domain, _ := cookie["domain"].(string); hostIn(domain, domains) {
			delete(cookie, "size")
			delete(cookie, "session")
			if expires, _ := cookie["expires"].(float64); expires <= 0 {
				delete(cookie, "expires")
			}
			site = append(site, cookie)
		}
	}
	return site
}

func (c *cdpConn) shareSignIn(ctx context.Context, domains []string) {
	site := c.siteCookies(ctx, domains)
	if len(site) == 0 {
		return
	}
	contexts, err := c.otherContexts(ctx)
	if err != nil {
		return
	}
	for _, id := range contexts {
		c.call(ctx, "", "Storage.setCookies", map[string]any{"cookies": site, "browserContextId": id}, nil)
	}
}

func (c *cdpConn) focus(ctx context.Context, targetID string) pageFocus {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	session, err := c.attach(ctx, targetID)
	if err != nil {
		return pageFocus{}
	}
	defer c.call(context.WithoutCancel(ctx), "", "Target.detachFromTarget", map[string]any{"sessionId": session}, nil)
	var res struct {
		Result struct {
			Value pageFocus `json:"value"`
		} `json:"result"`
	}
	expr := "({focused: document.hasFocus(), visible: document.visibilityState === 'visible'})"
	if c.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &res) != nil {
		return pageFocus{}
	}
	return res.Result.Value
}

func (c *cdpConn) reload(ctx context.Context, targetID string) error {
	session, err := c.attach(ctx, targetID)
	if err != nil {
		return err
	}
	return c.call(ctx, session, "Page.reload", nil, nil)
}

const (
	inputAny      = ""
	inputText     = "text"
	inputPassword = "password"
)

func (c *cdpConn) insertText(ctx context.Context, targetID, selector, text, expect string, submit bool) error {
	session, err := c.attach(ctx, targetID)
	if err != nil {
		return err
	}
	c.call(ctx, "", "Target.activateTarget", map[string]any{"targetId": targetID}, nil)
	if selector != "" {
		sel, _ := json.Marshal(selector)
		var res struct {
			Result struct {
				Value bool `json:"value"`
			} `json:"result"`
		}
		expr := "(() => { const el = document.querySelector(" + string(sel) + "); if (!el) return false; el.focus(); if ('value' in el) el.value = ''; return true })()"
		if err := c.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &res); err != nil {
			return err
		}
		if !res.Result.Value {
			return fmt.Errorf("no element matches %s", selector)
		}
	}
	var focused struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	focusedKind := "(() => { let el = document.activeElement; while (el && el.shadowRoot && el.shadowRoot.activeElement) el = el.shadowRoot.activeElement; if (!el || !('value' in el)) return 'none'; return el.type === 'password' ? 'password' : 'text' })()"
	if err := c.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": focusedKind, "returnByValue": true}, &focused); err == nil {
		switch kind := focused.Result.Value; {
		case kind == "none":
			return errors.New("no input field has focus: pass the field's selector, or click it and wait for the click to finish before calling fill_secret")
		case expect == inputPassword && kind != inputPassword:
			return errors.New("the focused field is not a password field, so nothing was typed: click the password field and wait for the click to finish, or pass its selector")
		case expect == inputText && kind == inputPassword:
			return errors.New("the focused field is a password field, so nothing was typed: click the field this value belongs in and wait for the click to finish, or pass its selector")
		}
	}
	if err := c.call(ctx, session, "Input.insertText", map[string]any{"text": text}, nil); err != nil || !submit {
		return err
	}
	enter := map[string]any{"key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13, "text": "\r"}
	if err := c.call(ctx, session, "Input.dispatchKeyEvent", merge(enter, "type", "keyDown"), nil); err != nil {
		return err
	}
	return c.call(ctx, session, "Input.dispatchKeyEvent", merge(enter, "type", "keyUp"), nil)
}

func merge(m map[string]any, key string, value any) map[string]any {
	out := map[string]any{key: value}
	for k, v := range m {
		out[k] = v
	}
	return out
}
