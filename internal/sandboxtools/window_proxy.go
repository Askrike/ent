package sandboxtools

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const cdpMessageLimit = 1 << 30

type windowProxy struct {
	listener net.Listener
	server   *http.Server
	registry *windowRegistry

	mu      sync.Mutex
	filters map[*windowFilter]bool
}

func startWindowProxy(registry *windowRegistry) (*windowProxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &windowProxy{listener: ln, registry: registry, filters: map[*windowFilter]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", p.serveVersion)
	mux.HandleFunc("/json/version/", p.serveVersion)
	mux.HandleFunc("/devtools/browser", p.serveBrowser)
	p.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go p.server.Serve(ln)
	return p, nil
}

func (p *windowProxy) endpoint() string {
	return "http://" + p.listener.Addr().String()
}

func (p *windowProxy) serveVersion(w http.ResponseWriter, r *http.Request) {
	info, err := chromeVersion(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	info["webSocketDebuggerUrl"] = "ws://" + p.listener.Addr().String() + "/devtools/browser"
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(info)
}

func (p *windowProxy) serveBrowser(w http.ResponseWriter, r *http.Request) {
	info, err := chromeVersion(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	upstreamURL, _ := info["webSocketDebuggerUrl"].(string)
	upstream, _, err := websocket.Dial(r.Context(), upstreamURL, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	client, err := websocket.Accept(w, r, nil)
	if err != nil {
		upstream.CloseNow()
		return
	}
	client.SetReadLimit(cdpMessageLimit)
	upstream.SetReadLimit(cdpMessageLimit)
	filter := newWindowFilter()
	p.mu.Lock()
	p.filters[filter] = true
	p.mu.Unlock()
	p.relay(client, upstream, filter)
	closeTargets(filter.ownedTargets())
	p.mu.Lock()
	delete(p.filters, filter)
	p.mu.Unlock()
	p.saveOwned()
}

func (p *windowProxy) relay(client, upstream *websocket.Conn, filter *windowFilter) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	toClient := newOutbox(ctx, client, cancel)
	toChrome := newOutbox(ctx, upstream, cancel)
	var mu sync.Mutex
	pump := func(from *websocket.Conn, handle func([]byte) filtered) {
		defer cancel()
		for {
			_, data, err := from.Read(ctx)
			if err != nil {
				return
			}
			mu.Lock()
			out := handle(data)
			toChrome.push(out.toChrome)
			toClient.push(out.toClient)
			mu.Unlock()
			if out.ownedChanged {
				p.saveOwned()
			}
		}
	}
	go pump(client, filter.fromClient)
	go pump(upstream, filter.fromChrome)
	<-ctx.Done()
	client.CloseNow()
	upstream.CloseNow()
}

type outbox struct {
	mu      sync.Mutex
	wake    chan struct{}
	pending [][]byte
}

func newOutbox(ctx context.Context, conn *websocket.Conn, fail context.CancelFunc) *outbox {
	o := &outbox{wake: make(chan struct{}, 1)}
	go func() {
		defer fail()
		for {
			select {
			case <-ctx.Done():
				return
			case <-o.wake:
			}
			o.mu.Lock()
			batch := o.pending
			o.pending = nil
			o.mu.Unlock()
			for _, m := range batch {
				if conn.Write(ctx, websocket.MessageText, m) != nil {
					return
				}
			}
		}
	}()
	return o
}

func (o *outbox) push(messages [][]byte) {
	if len(messages) == 0 {
		return
	}
	o.mu.Lock()
	o.pending = append(o.pending, messages...)
	o.mu.Unlock()
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

func (p *windowProxy) saveOwned() {
	p.mu.Lock()
	defer p.mu.Unlock()
	var targets []string
	for f := range p.filters {
		targets = append(targets, f.ownedTargets()...)
	}
	if len(targets) == 0 {
		p.registry.remove()
		return
	}
	p.registry.save(targets)
}

func (p *windowProxy) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p.server.Shutdown(ctx)
	p.mu.Lock()
	var targets []string
	for f := range p.filters {
		targets = append(targets, f.ownedTargets()...)
	}
	p.mu.Unlock()
	closeTargets(targets)
	p.registry.remove()
}

func closeTargets(targets []string) {
	if len(targets) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cdp, err := dialBrowser(ctx)
	if err != nil {
		return
	}
	defer cdp.Close()
	open, err := cdp.pages(ctx)
	if err != nil {
		return
	}
	for _, t := range open {
		for _, id := range targets {
			if t.TargetID == id {
				cdp.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": id}, nil)
			}
		}
	}
}

func closeAbandonedWindows() {
	targets, files := abandonedWindows(browserWindowsDir)
	closeTargets(targets)
	for _, f := range files {
		os.Remove(f)
	}
}
