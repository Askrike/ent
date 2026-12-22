package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const finderSource = `(sel, reveal) => {
  const visible = (el) => {
    const r = el.getBoundingClientRect();
    const s = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && s.visibility !== "hidden" && s.display !== "none" && !el.closest("[inert]");
  };
  let el = null;
  if (sel.startsWith("text=")) {
    const want = sel.slice(5).trim().toLowerCase();
    const candidates = [...document.querySelectorAll("button, a, [role=button], [role=tab], [role=menuitem], [role=option], summary, label, input[type=submit], li, h1, h2, h3, span, div, p, td")].filter(visible);
    const text = (c) => (c.innerText || c.value || c.getAttribute("aria-label") || "").replace(/\s+/g, " ").trim().toLowerCase();
    const exact = candidates.filter((c) => text(c) === want);
    const pool = exact.length ? exact : candidates.filter((c) => text(c).includes(want));
    pool.sort((a, b) => a.getBoundingClientRect().width * a.getBoundingClientRect().height - b.getBoundingClientRect().width * b.getBoundingClientRect().height);
    el = pool.find((c) => c.matches("button, a, [role=button], [role=tab], [role=menuitem], [role=option], summary, input")) || pool[0] || null;
  } else {
    el = [...document.querySelectorAll(sel)].find(visible) || null;
  }
  if (!el) return null;
  const before = el.getBoundingClientRect();
  const onTop = (rect) => {
    const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
    return !hit || el.contains(hit) || hit.contains(el);
  };
  const inView = before.top >= 0 && before.left >= 0 && before.bottom <= innerHeight && before.right <= innerWidth && onTop(before);
  if (!inView && reveal) el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  const r = el.getBoundingClientRect();
  window.__redrawLast = el;
  return { x: r.x + r.width / 2, y: r.y + r.height / 2 };
}`

var keyCodes = map[string]struct {
	code    string
	keyCode int
	text    string
}{
	"Enter":      {"Enter", 13, "\r"},
	"Escape":     {"Escape", 27, ""},
	"Tab":        {"Tab", 9, ""},
	"Backspace":  {"Backspace", 8, ""},
	"Delete":     {"Delete", 46, ""},
	"ArrowUp":    {"ArrowUp", 38, ""},
	"ArrowDown":  {"ArrowDown", 40, ""},
	"ArrowLeft":  {"ArrowLeft", 37, ""},
	"ArrowRight": {"ArrowRight", 39, ""},
	"Home":       {"Home", 36, ""},
	"End":        {"End", 35, ""},
	"PageDown":   {"PageDown", 34, ""},
	"PageUp":     {"PageUp", 33, ""},
	"Space":      {"Space", 32, " "},
}

func (r *recorder) locate(ctx context.Context, selector string, timeout time.Duration) (float64, float64, error) {
	return r.find(ctx, selector, timeout, true)
}

func (r *recorder) find(ctx context.Context, selector string, timeout time.Duration, reveal bool) (float64, float64, error) {
	encoded, _ := json.Marshal(selector)
	deadline := time.Now().Add(timeout)
	for {
		value, err := r.eval(ctx, "("+finderSource+")("+string(encoded)+", "+strconv.FormatBool(reveal)+")")
		if err != nil {
			return 0, 0, err
		}
		var point *struct{ X, Y float64 }
		json.Unmarshal(value, &point)
		if point != nil {
			return point.X, point.Y, nil
		}
		if time.Now().After(deadline) {
			return 0, 0, fmt.Errorf("no visible element for %s", selector)
		}
		sleepCtx(ctx, 50*time.Millisecond)
	}
}

func (r *recorder) mouse(ctx context.Context, kind string, x, y float64, clicks int) error {
	params := map[string]any{"type": kind, "x": x, "y": y, "button": "left", "clickCount": clicks}
	if kind == "mouseMoved" {
		params["button"] = "none"
	}
	return r.conn.call(ctx, r.session, "Input.dispatchMouseEvent", params, nil)
}

func (r *recorder) click(ctx context.Context, x, y float64, clicks int) error {
	if err := r.mouse(ctx, "mouseMoved", x, y, 0); err != nil {
		return err
	}
	for i := 1; i <= clicks; i++ {
		if err := r.mouse(ctx, "mousePressed", x, y, i); err != nil {
			return err
		}
		if err := r.mouse(ctx, "mouseReleased", x, y, i); err != nil {
			return err
		}
	}
	return nil
}

func (r *recorder) tap(ctx context.Context, x, y float64) error {
	point := []map[string]any{{"x": x, "y": y}}
	if err := r.conn.call(ctx, r.session, "Input.dispatchTouchEvent", map[string]any{"type": "touchStart", "touchPoints": point}, nil); err != nil {
		return err
	}
	return r.conn.call(ctx, r.session, "Input.dispatchTouchEvent", map[string]any{"type": "touchEnd", "touchPoints": []any{}}, nil)
}

func (r *recorder) press(ctx context.Context, combo string) error {
	parts := strings.Split(combo, "+")
	key := parts[len(parts)-1]
	modifiers := 0
	for _, m := range parts[:len(parts)-1] {
		switch strings.ToLower(m) {
		case "alt":
			modifiers |= 1
		case "ctrl", "control":
			modifiers |= 2
		case "meta", "cmd":
			modifiers |= 4
		case "shift":
			modifiers |= 8
		}
	}
	info, known := keyCodes[key]
	params := map[string]any{"key": key, "modifiers": modifiers}
	if known {
		params["code"] = info.code
		params["windowsVirtualKeyCode"] = info.keyCode
		if key == "Space" {
			params["key"] = " "
		}
	} else if len(key) == 1 {
		params["code"] = "Key" + strings.ToUpper(key)
		params["windowsVirtualKeyCode"] = int(strings.ToUpper(key)[0])
	}
	down := map[string]any{"type": "keyDown"}
	for k, v := range params {
		down[k] = v
	}
	text := info.text
	if !known && len(key) == 1 && modifiers&(2|4) == 0 {
		text = key
	}
	if text != "" {
		down["text"] = text
	}
	if err := r.conn.call(ctx, r.session, "Input.dispatchKeyEvent", down, nil); err != nil {
		return err
	}
	up := map[string]any{"type": "keyUp"}
	for k, v := range params {
		up[k] = v
	}
	return r.conn.call(ctx, r.session, "Input.dispatchKeyEvent", up, nil)
}

func unquote(rest string) string {
	rest = strings.TrimSpace(rest)
	if len(rest) >= 2 && strings.HasPrefix(rest, "\"") && strings.HasSuffix(rest, "\"") {
		return rest[1 : len(rest)-1]
	}
	return rest
}

func splitArgs(rest string) (string, string) {
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "\"") {
		if end := strings.Index(rest[1:], "\""); end >= 0 {
			return rest[1 : end+1], strings.TrimSpace(rest[end+2:])
		}
	}
	if i := firstTopLevelSpace(rest); i >= 0 {
		return rest[:i], strings.TrimSpace(rest[i+1:])
	}
	return rest, ""
}

func firstTopLevelSpace(s string) int {
	depth := 0
	var quote rune
	for i, c := range s {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			if depth > 0 || strings.ContainsRune("([", lastRune(s[:i])) {
				quote = c
			}
		case c == '[' || c == '(':
			depth++
		case c == ']' || c == ')':
			if depth > 0 {
				depth--
			}
		case c == ' ' && depth == 0:
			return i
		}
	}
	return -1
}

func lastRune(s string) rune {
	if s == "" {
		return 0
	}
	r := []rune(s)
	return r[len(r)-1]
}

func (r *recorder) runStep(ctx context.Context, line string) error {
	command, rest := splitArgs(line)
	switch command {
	case "goto":
		return r.navigate(ctx, rest)
	case "click", "dblclick", "tap", "hover":
		selector := unquote(rest)
		x, y, err := r.locate(ctx, selector, 10*time.Second)
		if err != nil {
			return err
		}
		switch command {
		case "click":
			return r.click(ctx, x, y, 1)
		case "dblclick":
			return r.click(ctx, x, y, 2)
		case "tap":
			return r.tap(ctx, x, y)
		default:
			return r.mouse(ctx, "mouseMoved", x, y, 0)
		}
	case "type", "fill":
		selector, text := splitArgs(rest)
		x, y, err := r.locate(ctx, selector, 10*time.Second)
		if err != nil {
			return err
		}
		if err := r.click(ctx, x, y, 1); err != nil {
			return err
		}
		if command == "fill" {
			if _, err := r.eval(ctx, "(() => { const el = window.__redrawLast; if (el && 'value' in el) { el.select && el.select(); } })()"); err != nil {
				return err
			}
			r.press(ctx, "Backspace")
		}
		return r.conn.call(ctx, r.session, "Input.insertText", map[string]any{"text": text}, nil)
	case "keys":
		return r.conn.call(ctx, r.session, "Input.insertText", map[string]any{"text": rest}, nil)
	case "press":
		return r.press(ctx, rest)
	case "wait":
		ms, err := strconv.Atoi(rest)
		if err != nil {
			return err
		}
		sleepCtx(ctx, time.Duration(ms)*time.Millisecond)
		return nil
	case "waitfor", "expect":
		defaultTimeout := 15 * time.Second
		if command == "expect" {
			defaultTimeout = 2 * time.Second
		}
		selector, timeout := selectorAndTimeout(rest, defaultTimeout)
		_, _, err := r.find(ctx, selector, timeout, false)
		return err
	case "waitgone":
		selector, timeout := selectorAndTimeout(rest, 15*time.Second)
		encoded, _ := json.Marshal(selector)
		return r.waitFor(ctx, "("+finderSource+")("+string(encoded)+") === null", timeout)
	case "eval":
		value, err := r.eval(ctx, rest)
		if err == nil && len(value) > 0 && string(value) != "null" {
			r.mark("eval-result", string(value))
		}
		return err
	case "viewport":
		fields := strings.Fields(rest)
		if len(fields) < 2 {
			return fmt.Errorf("viewport needs width and height")
		}
		width, _ := strconv.Atoi(fields[0])
		height, _ := strconv.Atoi(fields[1])
		return r.setViewport(ctx, width, height, len(fields) > 2 && fields[2] == "mobile")
	case "throttle":
		conditions := map[string]map[string]any{
			"none":    {"offline": false, "latency": 0, "downloadThroughput": -1, "uploadThroughput": -1},
			"offline": {"offline": true, "latency": 0, "downloadThroughput": -1, "uploadThroughput": -1},
			"slow3g":  {"offline": false, "latency": 400, "downloadThroughput": 50000, "uploadThroughput": 50000},
			"fast3g":  {"offline": false, "latency": 150, "downloadThroughput": 200000, "uploadThroughput": 90000},
		}
		params, ok := conditions[rest]
		if !ok {
			return fmt.Errorf("unknown throttle %q", rest)
		}
		return r.conn.call(ctx, r.session, "Network.emulateNetworkConditions", params, nil)
	case "reload":
		r.conn.call(ctx, r.session, "Page.reload", map[string]any{}, nil)
		return r.waitFor(ctx, "document.readyState === 'complete'", 30*time.Second)
	case "back", "forward":
		_, err := r.eval(ctx, "history."+command+"()")
		return err
	case "scroll":
		selector, amount := splitArgs(rest)
		dy, _ := strconv.Atoi(amount)
		x, y, err := r.locate(ctx, selector, 10*time.Second)
		if err != nil {
			return err
		}
		return r.conn.call(ctx, r.session, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": x, "y": y, "deltaX": 0, "deltaY": dy}, nil)
	case "media":
		return r.conn.call(ctx, r.session, "Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": rest}}}, nil)
	case "copycookies":
		from, to := splitArgs(rest)
		var got struct {
			Cookies []map[string]any `json:"cookies"`
		}
		if err := r.conn.call(ctx, r.session, "Network.getCookies", map[string]any{"urls": []string{from}}, &got); err != nil {
			return err
		}
		for _, cookie := range got.Cookies {
			params := map[string]any{"name": cookie["name"], "value": cookie["value"], "url": to, "path": "/", "secure": true, "httpOnly": cookie["httpOnly"], "sameSite": "Lax"}
			if err := r.conn.call(ctx, r.session, "Network.setCookie", params, nil); err != nil {
				return err
			}
		}
		r.mark("mark", fmt.Sprintf("copied %d cookies", len(got.Cookies)))
		return nil
	case "sh":
		r.mark("sh", rest)
		output, err := exec.CommandContext(ctx, "bash", "-c", rest).CombinedOutput()
		r.mark("sh-output", strings.TrimSpace(string(output)))
		if err != nil {
			return fmt.Errorf("sh %q: %w", rest, err)
		}
		return nil
	case "spawn":
		r.mark("spawn", rest)
		command := exec.Command("bash", "-c", rest)
		if err := command.Start(); err != nil {
			return err
		}
		go func() {
			output := ""
			if err := command.Wait(); err != nil {
				output = err.Error()
			}
			r.mark("spawn-done", strings.TrimSpace(rest+" "+output))
		}()
		return nil
	case "probe":
		name, selector := splitArgs(rest)
		p, err := parseProbe(name, selector)
		if err != nil {
			return err
		}
		if p.Selector == "" {
			return fmt.Errorf("probe needs a name and a selector")
		}
		r.probes = setProbe(r.probes, p)
		return r.installProbes(ctx)
	case "mark":
		r.mark("mark", rest)
		return nil
	case "shot":
		var shot struct {
			Data string `json:"data"`
		}
		if err := r.conn.call(ctx, r.session, "Page.captureScreenshot", map[string]any{"format": "png"}, &shot); err != nil {
			return err
		}
		r.mark("shot-done", rest)
		data, _ := base64.StdEncoding.DecodeString(shot.Data)
		os.MkdirAll(filepath.Join(r.out, "shots"), 0o755)
		return os.WriteFile(filepath.Join(r.out, "shots", rest+".png"), data, 0o644)
	}
	return fmt.Errorf("unknown step %q", command)
}

func selectorAndTimeout(rest string, fallback time.Duration) (string, time.Duration) {
	if i := strings.LastIndex(rest, " "); i >= 0 {
		if ms, err := strconv.Atoi(rest[i+1:]); err == nil {
			return unquote(rest[:i]), time.Duration(ms) * time.Millisecond
		}
	}
	return unquote(rest), fallback
}
