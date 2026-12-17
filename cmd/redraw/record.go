package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed observer.js
var observerSource string

type recordOptions struct {
	endpoint   string
	url        string
	attach     string
	out        string
	duration   time.Duration
	width      int
	height     int
	mobile     bool
	ignore     string
	steps      string
	settle     time.Duration
	keepTab    bool
	frameScale float64
	probes     string
}

type recorder struct {
	conn       *cdpConn
	session    string
	targetID   string
	out        string
	frames     *os.File
	events     *os.File
	logs       *os.File
	frameCount int
	mu         sync.Mutex
	started    time.Time
	requests   map[string]string
	probes     []probe
}

func (r *recorder) writeLine(file *os.File, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		return
	}
	r.mu.Lock()
	file.Write(append(data, '\n'))
	r.mu.Unlock()
}

func (r *recorder) mark(kind, label string) {
	r.writeLine(r.events, map[string]any{"k": kind, "label": label, "t": float64(time.Now().UnixNano()) / 1e6})
}

func record(ctx context.Context, opts recordOptions) error {
	if err := os.MkdirAll(filepath.Join(opts.out, "frames"), 0o755); err != nil {
		return err
	}
	conn, err := dialCDP(ctx, opts.endpoint)
	if err != nil {
		return err
	}
	defer conn.close()
	probes, err := loadProbes(opts.probes)
	if err != nil {
		return err
	}
	r := &recorder{conn: conn, out: opts.out, started: time.Now(), probes: probes}
	for name, target := range map[string]**os.File{"frames.jsonl": &r.frames, "events.jsonl": &r.events, "logs.jsonl": &r.logs} {
		file, err := os.Create(filepath.Join(opts.out, name))
		if err != nil {
			return err
		}
		defer file.Close()
		*target = file
	}
	if err := r.openTarget(ctx, opts); err != nil {
		return err
	}
	if !opts.keepTab && opts.attach == "" {
		defer conn.call(context.Background(), "", "Target.closeTarget", map[string]any{"targetId": r.targetID}, nil)
	}
	done := make(chan struct{})
	go r.pump(ctx, done)
	if err := r.setup(ctx, opts); err != nil {
		return err
	}
	if opts.url != "" && opts.attach == "" {
		if err := r.navigate(ctx, opts.url); err != nil {
			return err
		}
	}
	if opts.steps != "" {
		if err := r.runSteps(ctx, opts.steps); err != nil {
			r.mark("step-error", err.Error())
			fmt.Fprintln(os.Stderr, "step failed:", err)
		}
		sleepCtx(ctx, opts.settle)
	} else {
		sleepCtx(ctx, opts.duration)
	}
	conn.call(context.Background(), r.session, "Page.stopScreencast", nil, nil)
	time.Sleep(300 * time.Millisecond)
	fmt.Fprintf(os.Stderr, "recorded %d frames in %s to %s\n", r.frameCount, time.Since(r.started).Round(time.Millisecond), opts.out)
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (r *recorder) openTarget(ctx context.Context, opts recordOptions) error {
	if opts.attach != "" {
		var targets struct {
			TargetInfos []struct {
				TargetID string `json:"targetId"`
				Type     string `json:"type"`
				URL      string `json:"url"`
			} `json:"targetInfos"`
		}
		if err := r.conn.call(ctx, "", "Target.getTargets", nil, &targets); err != nil {
			return err
		}
		for _, info := range targets.TargetInfos {
			if info.Type == "page" && strings.Contains(info.URL, opts.attach) {
				r.targetID = info.TargetID
				break
			}
		}
		if r.targetID == "" {
			return fmt.Errorf("no page whose URL contains %q", opts.attach)
		}
	} else {
		var created struct {
			TargetID string `json:"targetId"`
		}
		if err := r.conn.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "newWindow": true, "width": opts.width, "height": opts.height}, &created); err != nil {
			return err
		}
		r.targetID = created.TargetID
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := r.conn.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": r.targetID, "flatten": true}, &attached); err != nil {
		return err
	}
	r.session = attached.SessionID
	return nil
}

func (r *recorder) setup(ctx context.Context, opts recordOptions) error {
	s := r.session
	for _, domain := range []string{"Page.enable", "Runtime.enable", "Log.enable", "Network.enable"} {
		if err := r.conn.call(ctx, s, domain, nil, nil); err != nil {
			return err
		}
	}
	r.conn.call(ctx, s, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	if opts.attach == "" || opts.mobile {
		if err := r.setViewport(ctx, opts.width, opts.height, opts.mobile); err != nil {
			return err
		}
	}
	if err := r.conn.call(ctx, s, "Runtime.addBinding", map[string]any{"name": "__redraw"}, nil); err != nil {
		return err
	}
	prelude := ""
	if opts.ignore != "" {
		encoded, _ := json.Marshal(opts.ignore)
		prelude = "window.__redrawIgnore = " + string(encoded) + ";\n"
	}
	source := prelude + r.probesScript() + observerSource
	if err := r.conn.call(ctx, s, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": source}, nil); err != nil {
		return err
	}
	r.conn.call(ctx, s, "Runtime.evaluate", map[string]any{"expression": source}, nil)
	maxWidth := int(float64(opts.width) * opts.frameScale)
	maxHeight := int(float64(opts.height) * opts.frameScale)
	return r.conn.call(ctx, s, "Page.startScreencast", map[string]any{"format": "png", "everyNthFrame": 1, "maxWidth": maxWidth, "maxHeight": maxHeight}, nil)
}

func (r *recorder) probesScript() string {
	encoded, _ := json.Marshal(r.probes)
	return "window.__redrawProbes = " + string(encoded) + ";\n"
}

func (r *recorder) installProbes(ctx context.Context) error {
	source := r.probesScript() + "window.__redrawScheduleState && window.__redrawScheduleState();\n"
	if err := r.conn.call(ctx, r.session, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": source}, nil); err != nil {
		return err
	}
	_, err := r.eval(ctx, source)
	return err
}

func (r *recorder) setViewport(ctx context.Context, width, height int, mobile bool) error {
	scale := 1.0
	if mobile {
		scale = 3
	}
	if err := r.conn.call(ctx, r.session, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": scale, "mobile": mobile}, nil); err != nil {
		return err
	}
	return r.conn.call(ctx, r.session, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": mobile, "maxTouchPoints": 5}, nil)
}

func (r *recorder) pump(ctx context.Context, done chan struct{}) {
	defer close(done)
	for event := range r.conn.events {
		if event.SessionID != r.session {
			continue
		}
		switch event.Method {
		case "Page.screencastFrame":
			r.handleFrame(ctx, event.Params)
		case "Runtime.bindingCalled":
			var call struct {
				Name    string `json:"name"`
				Payload string `json:"payload"`
			}
			if json.Unmarshal(event.Params, &call) != nil || call.Name != "__redraw" {
				continue
			}
			var batch []json.RawMessage
			if json.Unmarshal([]byte(call.Payload), &batch) != nil {
				continue
			}
			r.mu.Lock()
			for _, item := range batch {
				r.events.Write(append(item, '\n'))
			}
			r.mu.Unlock()
		case "Network.requestWillBeSent":
			var p struct {
				RequestID string `json:"requestId"`
				Request   struct {
					URL string `json:"url"`
				} `json:"request"`
			}
			if json.Unmarshal(event.Params, &p) == nil {
				if r.requests == nil {
					r.requests = map[string]string{}
				}
				r.requests[p.RequestID] = p.Request.URL
			}
		case "Network.loadingFinished":
			var p struct {
				RequestID string `json:"requestId"`
			}
			if json.Unmarshal(event.Params, &p) == nil {
				delete(r.requests, p.RequestID)
			}
		case "Runtime.exceptionThrown", "Runtime.consoleAPICalled", "Log.entryAdded", "Network.loadingFailed", "Network.responseReceived", "Page.frameNavigated", "Page.javascriptDialogOpening":
			r.handleLog(event)
		}
	}
}

func (r *recorder) handleFrame(ctx context.Context, params json.RawMessage) {
	var frame struct {
		Data      string `json:"data"`
		SessionID int    `json:"sessionId"`
		Metadata  struct {
			Timestamp float64 `json:"timestamp"`
		} `json:"metadata"`
	}
	if json.Unmarshal(params, &frame) != nil {
		return
	}
	r.conn.send(ctx, r.session, "Page.screencastFrameAck", map[string]any{"sessionId": frame.SessionID})
	data, err := base64.StdEncoding.DecodeString(frame.Data)
	if err != nil {
		return
	}
	r.frameCount++
	name := fmt.Sprintf("%06d.png", r.frameCount)
	os.WriteFile(filepath.Join(r.out, "frames", name), data, 0o644)
	r.writeLine(r.frames, map[string]any{"file": name, "t": frame.Metadata.Timestamp * 1000})
}

func (r *recorder) handleLog(event cdpEvent) {
	t := float64(time.Now().UnixNano()) / 1e6
	switch event.Method {
	case "Runtime.exceptionThrown":
		var p struct {
			ExceptionDetails struct {
				Text      string `json:"text"`
				URL       string `json:"url"`
				Line      int    `json:"lineNumber"`
				Exception struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		json.Unmarshal(event.Params, &p)
		d := p.ExceptionDetails
		r.writeLine(r.logs, map[string]any{"t": t, "k": "exception", "msg": firstLine(d.Exception.Description + " " + d.Text), "src": d.URL + ":" + strconv.Itoa(d.Line)})
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Value       any    `json:"value"`
				Description string `json:"description"`
			} `json:"args"`
		}
		json.Unmarshal(event.Params, &p)
		if p.Type != "error" && p.Type != "warning" && p.Type != "assert" {
			return
		}
		parts := []string{}
		for _, a := range p.Args {
			if a.Value != nil {
				parts = append(parts, fmt.Sprint(a.Value))
			} else {
				parts = append(parts, a.Description)
			}
		}
		r.writeLine(r.logs, map[string]any{"t": t, "k": "console-" + p.Type, "msg": firstLine(strings.Join(parts, " "))})
	case "Log.entryAdded":
		var p struct {
			Entry struct {
				Level  string `json:"level"`
				Text   string `json:"text"`
				URL    string `json:"url"`
				Source string `json:"source"`
			} `json:"entry"`
		}
		json.Unmarshal(event.Params, &p)
		if p.Entry.Level != "error" && p.Entry.Level != "warning" {
			return
		}
		r.writeLine(r.logs, map[string]any{"t": t, "k": "log-" + p.Entry.Level, "msg": firstLine(p.Entry.Text), "src": p.Entry.URL})
	case "Network.loadingFailed":
		var p struct {
			RequestID string `json:"requestId"`
			ErrorText string `json:"errorText"`
			Canceled  bool   `json:"canceled"`
			Type      string `json:"type"`
		}
		json.Unmarshal(event.Params, &p)
		url := r.requests[p.RequestID]
		delete(r.requests, p.RequestID)
		r.writeLine(r.logs, map[string]any{"t": t, "k": "net-failed", "msg": strings.TrimSpace(p.ErrorText + " " + url), "canceled": p.Canceled, "type": p.Type})
	case "Network.responseReceived":
		var p struct {
			Type     string `json:"type"`
			Response struct {
				URL    string `json:"url"`
				Status int    `json:"status"`
			} `json:"response"`
		}
		json.Unmarshal(event.Params, &p)
		if p.Response.Status < 400 {
			return
		}
		r.writeLine(r.logs, map[string]any{"t": t, "k": "http-" + strconv.Itoa(p.Response.Status), "msg": p.Response.URL, "type": p.Type})
	case "Page.frameNavigated":
		var p struct {
			Frame struct {
				ParentID string `json:"parentId"`
				URL      string `json:"url"`
			} `json:"frame"`
		}
		json.Unmarshal(event.Params, &p)
		if p.Frame.ParentID == "" {
			r.writeLine(r.events, map[string]any{"t": t, "k": "navigated", "url": p.Frame.URL})
		}
	case "Page.javascriptDialogOpening":
		var p struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		}
		json.Unmarshal(event.Params, &p)
		r.writeLine(r.logs, map[string]any{"t": t, "k": "dialog-" + p.Type, "msg": p.Message})
		go r.conn.call(context.Background(), r.session, "Page.handleJavaScriptDialog", map[string]any{"accept": true}, nil)
	}
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return text
}

func (r *recorder) navigate(ctx context.Context, url string) error {
	r.mark("step", "goto "+url)
	if err := r.conn.call(ctx, r.session, "Page.navigate", map[string]any{"url": url}, nil); err != nil {
		return err
	}
	return r.waitFor(ctx, "document.readyState === 'complete'", 30*time.Second)
}

func (r *recorder) eval(ctx context.Context, expression string) (json.RawMessage, error) {
	var result struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err := r.conn.call(ctx, r.session, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true, "awaitPromise": true, "userGesture": true}, &result)
	if err != nil {
		return nil, err
	}
	if result.ExceptionDetails != nil {
		return nil, fmt.Errorf("%s", firstLine(result.ExceptionDetails.Exception.Description+" "+result.ExceptionDetails.Text))
	}
	return result.Result.Value, nil
}

func (r *recorder) waitFor(ctx context.Context, expression string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		value, err := r.eval(ctx, "!!("+expression+")")
		if err == nil && string(value) == "true" {
			return nil
		}
		sleepCtx(ctx, 50*time.Millisecond)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return fmt.Errorf("timed out waiting for %s", expression)
}

func (r *recorder) runSteps(ctx context.Context, path string) error {
	var scanner *bufio.Scanner
	if path == "-" {
		scanner = bufio.NewScanner(os.Stdin)
	} else {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		scanner = bufio.NewScanner(file)
	}
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		r.mark("step", line)
		if err := r.runStep(ctx, line); err != nil {
			return fmt.Errorf("line %d %q: %w", lineNumber, line, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return scanner.Err()
}
