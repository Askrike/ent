package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/tunnel"
)

type Worker struct {
	paths  Paths
	cfg    Config
	net    Network
	vms    *Manager
	images *ImageBuilder
	log    *slog.Logger
	cpu    cpuSampler
	ctrlMu sync.Mutex
	ctrl   net.Conn
	policy sync.Mutex
}

func Run(ctx context.Context, root string) error {
	p := Paths{Root: root}
	cfg, err := LoadConfig(p)
	if err != nil {
		return err
	}
	n, err := ParseNetwork(cfg.Subnet)
	if err != nil {
		return err
	}
	if _, err := hostReserveFor(p); err != nil {
		return err
	}
	w := &Worker{paths: p, cfg: cfg, net: n, log: slog.Default()}
	if !kvmAvailable() {
		w.log.Warn("/dev/kvm is not available; this worker cannot run sandboxes")
	}
	if err := CheckControlPlaneURL(cfg.URL, cfg.InsecureHTTP); err != nil {
		w.log.Warn("the control plane URL is not secure; re-register over https", "err", err)
	}
	if err := EnsureHostDeps(ctx, p); err != nil {
		return err
	}
	refreshUnit(root)
	if err := secureHostLayout(p); err != nil {
		return fmt.Errorf("secure the data directory: %w", err)
	}
	if err := n.Setup(loadNetworkPolicy(p, w.log).BlockedTCPPorts); err != nil {
		return fmt.Errorf("network setup: %w", err)
	}
	w.vms = NewManager(p, n, func(ws api.WorkerSandbox) { w.send(api.MsgSandbox, ws) })
	w.images = NewImageBuilder(p, n, func(st api.ImageStatus) { w.send(api.MsgImage, st) })
	if err := w.vms.Load(); err != nil {
		return err
	}
	if err := w.images.MigrateLegacy(); err != nil {
		w.log.Warn("could not migrate base image", "err", err)
	}
	w.images.inUse = w.vms.BasesInUse
	w.vms.onDelete = func() { w.images.GC(w.vms.BasesInUse()) }
	if err := w.fetchAgent(ctx); err != nil {
		w.log.Warn("could not download ent-agent from the control plane", "err", err)
	}
	w.vms.Adopt(ctx)
	go w.serveMetadata(ctx)
	go w.images.Ensure(ctx)
	go w.statsLoop(ctx)
	go w.selfUpdateLoop(ctx)
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := w.connect(ctx)
		if ctx.Err() != nil {
			break
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		w.log.Warn("control plane connection lost; reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
	return nil
}

func (w *Worker) fetchAgent(ctx context.Context) error {
	arch := nodeInfo(w.paths).Arch
	changed, err := downloadBinary(ctx, http.DefaultClient, w.cfg.URL+"/download/ent-agent-linux-"+arch, w.paths.Agent())
	if changed {
		w.log.Info("downloaded ent-agent from the control plane")
	}
	return err
}

func (w *Worker) refreshAgent(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := w.fetchAgent(ctx); err != nil {
		w.log.Warn("could not refresh ent-agent from the control plane", "err", err)
	}
}

func wsURL(base, path string) string {
	if strings.HasPrefix(base, "https://") {
		return "wss://" + strings.TrimPrefix(base, "https://") + path
	}
	return "ws://" + strings.TrimPrefix(base, "http://") + path
}

func (w *Worker) connect(ctx context.Context) error {
	dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	ws, resp, err := websocket.Dial(dialCtx, wsURL(w.cfg.URL, "/api/v1/workers/connect"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + w.cfg.NodeToken}},
	})
	cancel()
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return errors.New("the control plane does not recognise this worker (was it deleted?); re-register with 'ent worker join'")
		}
		return err
	}
	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()
	nc := tunnel.WSConn(connCtx, ws)
	sess, err := yamux.Server(nc, tunnel.YamuxConfig())
	if err != nil {
		return err
	}
	defer sess.Close()
	acceptCtx, acceptCancel := context.WithTimeout(ctx, 30*time.Second)
	ctrl, err := acceptWithContext(acceptCtx, sess)
	acceptCancel()
	if err != nil {
		return fmt.Errorf("control stream: %w", err)
	}
	w.ctrlMu.Lock()
	w.ctrl = ctrl
	w.ctrlMu.Unlock()
	defer func() {
		w.ctrlMu.Lock()
		w.ctrl = nil
		w.ctrlMu.Unlock()
	}()
	hello := api.WorkerHello{Info: nodeInfo(w.paths), Stats: w.stats(), Image: w.images.Status(), Sandboxes: w.vms.List()}
	if err := w.send(api.MsgHello, hello); err != nil {
		return err
	}
	w.log.Info("connected to control plane", "url", w.cfg.URL, "node", w.cfg.Name)
	go w.refreshAgent(connCtx)
	go w.checkSelfUpdate(connCtx)
	go func() {
		for {
			stream, err := sess.Accept()
			if err != nil {
				return
			}
			go w.handleStream(stream)
		}
	}()
	r := bufio.NewReader(ctrl)
	for {
		var m api.WorkerMessage
		if err := agentproto.ReadJSONLine(r, &m); err != nil {
			return err
		}
		go w.handleRequest(ctx, m)
	}
}

func acceptWithContext(ctx context.Context, sess *yamux.Session) (net.Conn, error) {
	type result struct {
		c   net.Conn
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := sess.Accept()
		ch <- result{c, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.c, r.err
	}
}

func (w *Worker) send(typ string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return w.sendMessage(api.WorkerMessage{Type: typ, Payload: b})
}

func (w *Worker) sendMessage(m api.WorkerMessage) error {
	w.ctrlMu.Lock()
	defer w.ctrlMu.Unlock()
	if w.ctrl == nil {
		return errors.New("not connected")
	}
	w.ctrl.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return agentproto.WriteJSONLine(w.ctrl, m)
}

func resultMessage(id uint64, payload any, err error) api.WorkerMessage {
	m := api.WorkerMessage{ID: id, Type: api.MsgResult}
	if err != nil {
		m.Error = err.Error()
	}
	if payload != nil {
		m.Payload, _ = json.Marshal(payload)
	}
	return m
}

func (w *Worker) reply(id uint64, payload any, err error) {
	w.sendMessage(resultMessage(id, payload, err))
}

func (w *Worker) handleRequest(ctx context.Context, m api.WorkerMessage) {
	req, err := decodeRequest(m)
	if err != nil {
		w.log.Warn("refused a request from the control plane", "type", m.Type, "err", err)
		w.reply(m.ID, nil, err)
		return
	}
	switch req := req.(type) {
	case api.SandboxSpec:
		w.log.Info("creating sandbox", "id", req.ID, "name", req.Name)
		ws, err := w.vms.Create(ctx, req)
		w.reply(m.ID, ws, err)
	case api.SandboxRef:
		switch m.Type {
		case api.MsgStartSandbox:
			ws, err := w.vms.Start(ctx, req.ID, req.Name)
			w.reply(m.ID, ws, err)
		case api.MsgStopSandbox:
			ws, err := w.vms.Stop(ctx, req.ID, req.Force)
			w.reply(m.ID, ws, err)
		case api.MsgDeleteSandbox:
			w.log.Info("deleting sandbox", "id", req.ID)
			w.reply(m.ID, nil, w.vms.Delete(ctx, req.ID))
		default:
			w.reply(m.ID, nil, fmt.Errorf("unhandled request %q", m.Type))
		}
	case api.NetworkPolicy:
		w.reply(m.ID, nil, w.applyNetworkPolicy(req))
	case buildImageRequest:
		if !w.images.Rebuild(ctx) {
			w.reply(m.ID, nil, errors.New("an image build is already running"))
			return
		}
		w.reply(m.ID, nil, nil)
	case updateWorkerRequest:
		started, err := w.updateNow(ctx)
		if err != nil {
			w.log.Warn("could not update this worker on request", "err", err)
		}
		w.reply(m.ID, api.WorkerUpdateResult{Started: started}, err)
	default:
		w.reply(m.ID, nil, fmt.Errorf("unhandled request %q", m.Type))
	}
}

func (w *Worker) handleStream(stream net.Conn) {
	defer stream.Close()
	r := bufio.NewReader(stream)
	stream.SetReadDeadline(time.Now().Add(30 * time.Second))
	var hdr api.StreamHeader
	if err := agentproto.ReadJSONLine(r, &hdr); err != nil {
		return
	}
	stream.SetReadDeadline(time.Time{})
	if err := checkStreamHeader(hdr); err != nil {
		w.log.Warn("refused a stream from the control plane", "err", err)
		if hdr.Import != nil {
			writeResult(stream, api.WorkerSandbox{}, err)
			return
		}
		agentproto.WriteJSONLine(stream, agentproto.Response{OK: false, Error: err.Error()})
		return
	}
	switch {
	case hdr.Export != "":
		export := w.vms.Export
		if hdr.Layers {
			export = w.vms.ExportLayers
		}
		if err := export(hdr.Export, stream); err != nil {
			w.log.Warn("export failed", "sandbox", hdr.Export, "err", err)
		}
		return
	case hdr.Import != nil:
		w.log.Info("receiving sandbox", "id", hdr.Import.ID, "name", hdr.Import.Name)
		w.vms.Import(*hdr.Import, r, stream)
		return
	}
	agent, err := w.vms.DialAgent(hdr.Sandbox)
	if err != nil {
		agentproto.WriteJSONLine(stream, agentproto.Response{OK: false, Error: err.Error()})
		return
	}
	tunnel.Pipe(&agentproto.Conn{Conn: stream, R: r}, agent)
}

func (w *Worker) statsLoop(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.send(api.MsgStats, w.stats())
		}
	}
}

func metadataPathAllowed(p string) bool {
	return strings.HasPrefix(p, "/v1/") && path.Clean(p) == p && !strings.Contains(p, "..")
}

func (w *Worker) serveMetadata(ctx context.Context) {
	target, err := url.Parse(w.cfg.URL)
	if err != nil {
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			ip, _, _ := net.SplitHostPort(pr.In.RemoteAddr)
			id := w.vms.byIP(ip)
			pr.SetURL(target)
			pr.Out.URL.Path = "/api/v1/meta/" + strings.TrimPrefix(pr.In.URL.Path, "/v1/")
			pr.Out.Host = target.Host
			pr.Out.Header.Set("Authorization", "Bearer "+w.cfg.NodeToken)
			pr.Out.Header.Set(api.HeaderSandbox, id)
		},
	}
	handler := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if w.vms.byIP(ip) == "" || !metadataPathAllowed(r.URL.Path) {
			http.Error(rw, `{"error":"not found"}`, http.StatusNotFound)
			return
		}
		proxy.ServeHTTP(rw, r)
	})
	addr := net.JoinHostPort(w.net.Gateway.String(), fmt.Sprint(api.MetadataPort))
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	for ctx.Err() == nil {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			w.log.Warn("metadata server failed; retrying", "err", err)
			time.Sleep(3 * time.Second)
		}
	}
}

func (m *Manager) byIP(ip string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.vms {
		if v.IP == ip {
			return v.ID
		}
	}
	return ""
}
