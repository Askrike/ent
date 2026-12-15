package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/tunnel"
)

var ErrNodeOffline = errors.New("worker is offline")

type Hub struct {
	s       *Server
	mu      sync.Mutex
	conns   map[string]*workerConn
	nextID  atomic.Uint64
	streams streamCounts
}

type workerConn struct {
	nodeID  string
	sess    *yamux.Session
	ctrl    net.Conn
	wmu     sync.Mutex
	pmu     sync.Mutex
	pending map[uint64]chan api.WorkerMessage
}

func NewHub(s *Server) *Hub {
	return &Hub{s: s, conns: map[string]*workerConn{}}
}

func (h *Hub) Connected(nodeID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.conns[nodeID]
	return ok
}

func (h *Hub) conn(nodeID string) (*workerConn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.conns[nodeID]
	if !ok {
		return nil, ErrNodeOffline
	}
	return c, nil
}

func (c *workerConn) send(m api.WorkerMessage) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.ctrl.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return agentproto.WriteJSONLine(c.ctrl, m)
}

func (h *Hub) Request(ctx context.Context, nodeID, typ string, payload any) (json.RawMessage, error) {
	c, err := h.conn(nodeID)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	id := h.nextID.Add(1)
	ch := make(chan api.WorkerMessage, 1)
	c.pmu.Lock()
	c.pending[id] = ch
	c.pmu.Unlock()
	defer func() {
		c.pmu.Lock()
		delete(c.pending, id)
		c.pmu.Unlock()
	}()
	if err := c.send(api.WorkerMessage{ID: id, Type: typ, Payload: body}); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.sess.CloseChan():
		return nil, ErrNodeOffline
	case m := <-ch:
		if m.Error != "" {
			return nil, errors.New(m.Error)
		}
		return m.Payload, nil
	}
}

func abandon(conn net.Conn) {
	conn.SetDeadline(time.Now())
	conn.Close()
}

func (h *Hub) DialSandbox(ctx context.Context, sandboxID string) (net.Conn, error) {
	rec, err := h.s.store.Sandbox(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	if rec.State != api.SandboxRunning && rec.State != api.SandboxStarting {
		return nil, fmt.Errorf("sandbox %s is %s", rec.Name, rec.State)
	}
	stream, err := h.OpenStream(ctx, rec.NodeID, api.StreamHeader{Sandbox: rec.ID})
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return nil, fmt.Errorf("sandbox %s did not answer: %w", rec.Name, err)
	}
	if err != nil {
		return nil, err
	}
	return h.streams.track(rec.ID, stream), nil
}

func (h *Hub) OpenStream(ctx context.Context, nodeID string, hdr api.StreamHeader) (net.Conn, error) {
	c, err := h.conn(nodeID)
	if err != nil {
		return nil, err
	}
	type dialed struct {
		stream net.Conn
		err    error
	}
	done := make(chan dialed, 1)
	go func() {
		stream, err := c.sess.Open()
		if err == nil {
			if err = agentproto.WriteJSONLine(stream, hdr); err != nil {
				stream.Close()
			}
		}
		done <- dialed{stream, err}
	}()
	select {
	case d := <-done:
		return d.stream, d.err
	case <-ctx.Done():
		go func() {
			if d := <-done; d.err == nil {
				abandon(d.stream)
			}
		}()
		return nil, ctx.Err()
	}
}

func (h *Hub) DialAgent(ctx context.Context, sandboxID string, req agentproto.Request) (*agentproto.Conn, error) {
	conn, err := h.DialSandbox(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	if req.Reattach {
		markReattachable(conn)
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	c, _, err := agentproto.Handshake(conn, req)
	conn.SetDeadline(time.Time{})
	if err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

func (s *Server) workerNode(w http.ResponseWriter, r *http.Request) (api.Node, bool) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	node, err := s.store.NodeByTokenHash(r.Context(), hashToken(token))
	if err != nil || token == "" {
		writeError(w, http.StatusUnauthorized, "unknown worker")
		return api.Node{}, false
	}
	return node, true
}

func (s *Server) handleWorkerConnect(w http.ResponseWriter, r *http.Request) {
	node, ok := s.workerNode(w, r)
	if !ok {
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	netConn := tunnel.WSConn(ctx, ws)
	sess, err := yamux.Client(netConn, tunnel.YamuxConfig())
	if err != nil {
		ws.Close(websocket.StatusInternalError, "yamux")
		return
	}
	defer sess.Close()
	ctrl, err := sess.Open()
	if err != nil {
		return
	}
	reader := bufio.NewReader(ctrl)
	ctrl.SetReadDeadline(time.Now().Add(30 * time.Second))
	var first api.WorkerMessage
	if err := agentproto.ReadJSONLine(reader, &first); err != nil || first.Type != api.MsgHello {
		s.log.Warn("worker handshake failed", "node", node.Name, "err", err)
		return
	}
	ctrl.SetReadDeadline(time.Time{})
	var hello api.WorkerHello
	json.Unmarshal(first.Payload, &hello)

	c := &workerConn{nodeID: node.ID, sess: sess, ctrl: ctrl, pending: map[uint64]chan api.WorkerMessage{}}
	s.hub.mu.Lock()
	if old, ok := s.hub.conns[node.ID]; ok {
		old.sess.Close()
	}
	s.hub.conns[node.ID] = c
	s.hub.mu.Unlock()
	defer func() {
		s.hub.mu.Lock()
		lost := s.hub.conns[node.ID] == c
		if lost {
			delete(s.hub.conns, node.ID)
		}
		s.hub.mu.Unlock()
		if lost {
			if err := s.store.CloseNodeUsage(context.Background(), node.ID, time.Now()); err != nil {
				s.log.Warn("closing usage of a lost worker failed", "node", node.Name, "err", err)
			}
		}
		s.store.UpdateNodeRuntime(context.Background(), node.ID, nil, nil, nil, "")
		s.publishNode(node.ID)
		s.publishNodeSandboxes(node.ID)
		s.log.Info("worker disconnected", "node", node.Name)
	}()

	s.ingestHostStats(r.Context(), node.ID, hello.Stats.SandboxHost, time.Now())
	hello.Stats.SandboxHost = nil
	s.store.UpdateNodeRuntime(r.Context(), node.ID, &hello.Info, &hello.Stats, &hello.Image, s.clientIP(r))
	s.log.Info("worker connected", "node", node.Name, "version", hello.Info.Version, "sandboxes", len(hello.Sandboxes))
	s.publishNode(node.ID)
	s.publishNodeSandboxes(node.ID)
	go func() {
		s.sendNetworkPolicy(node.ID)
		s.reconcile(node.ID, hello.Sandboxes)
		s.reconfigureNode(node.ID)
	}()

	for {
		var m api.WorkerMessage
		if err := agentproto.ReadJSONLine(reader, &m); err != nil {
			return
		}
		s.handleWorkerMessage(c, m)
	}
}

func (s *Server) handleWorkerMessage(c *workerConn, m api.WorkerMessage) {
	ctx := context.Background()
	switch m.Type {
	case api.MsgResult:
		c.pmu.Lock()
		ch, ok := c.pending[m.ID]
		c.pmu.Unlock()
		if ok {
			select {
			case ch <- m:
			default:
			}
		}
	case api.MsgStats:
		var st api.NodeStats
		if json.Unmarshal(m.Payload, &st) == nil {
			host := st.SandboxHost
			st.SandboxHost = nil
			s.ingestHostStats(ctx, c.nodeID, host, time.Now())
			s.store.UpdateNodeRuntime(ctx, c.nodeID, nil, &st, nil, "")
			s.publishNode(c.nodeID)
		}
	case api.MsgImage:
		var im api.ImageStatus
		if json.Unmarshal(m.Payload, &im) == nil {
			s.store.UpdateNodeRuntime(ctx, c.nodeID, nil, nil, &im, "")
			s.publishNode(c.nodeID)
		}
	case api.MsgSandbox:
		var ws api.WorkerSandbox
		if json.Unmarshal(m.Payload, &ws) == nil {
			s.applyWorkerSandbox(c.nodeID, ws)
		}
	}
}

func (s *Server) publishNodeSandboxes(nodeID string) {
	recs, err := s.store.ListSandboxes(context.Background(), nodeID)
	if err != nil {
		return
	}
	for _, rec := range recs {
		s.publishSandbox(rec.ID)
	}
}

func (s *Server) applyWorkerSandbox(nodeID string, ws api.WorkerSandbox) {
	ctx := context.Background()
	rec, err := s.store.Sandbox(ctx, ws.ID)
	if err != nil || rec.NodeID != nodeID {
		return
	}
	if rec.State == api.SandboxDeleting {
		return
	}
	if _, restarting := s.restarting.Load(ws.ID); restarting && (ws.State == api.SandboxStopping || ws.State == api.SandboxStopped) {
		s.endLoginRequests(ws.ID)
		s.endSecretRequests(ws.ID)
		return
	}
	var ip *string
	if ws.IP != "" {
		ip = &ws.IP
	}
	prev := rec.State
	s.store.SetSandboxState(ctx, ws.ID, ws.State, ip, ws.Error)
	s.publishSandbox(ws.ID)
	if prev != ws.State {
		s.publishNode(nodeID)
	}
	if prev != ws.State {
		s.endLoginRequests(ws.ID)
		s.endSecretRequests(ws.ID)
	}
	if ws.State == api.SandboxRunning && prev != api.SandboxRunning {
		go s.provision(ws.ID)
	}
	if rec.TemplateCopy() {
		s.settleTemplateCopy(ctx, ws.ID)
	}
}

func (s *Server) reconcile(nodeID string, reported []api.WorkerSandbox) {
	ctx := context.Background()
	known := map[string]api.WorkerSandbox{}
	for _, ws := range reported {
		known[ws.ID] = ws
	}
	recs, err := s.store.ListSandboxes(ctx, nodeID)
	if err != nil {
		return
	}
	inDB := map[string]bool{}
	for _, rec := range recs {
		inDB[rec.ID] = true
		ws, ok := known[rec.ID]
		switch {
		case rec.State == api.SandboxDeleting:
			go s.finishDelete(rec.ID)
		case ok:
			s.applyWorkerSandbox(nodeID, ws)
		case rec.State == api.SandboxCreating || rec.State == api.SandboxPending:
		default:
			s.store.SetSandboxState(ctx, rec.ID, api.SandboxError, nil, "the worker no longer has this sandbox")
			s.publishSandbox(rec.ID)
		}
	}
	for id := range known {
		if !inDB[id] {
			s.log.Warn("deleting orphaned sandbox on worker", "node", nodeID, "sandbox", id)
			reqCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			s.hub.Request(reqCtx, nodeID, api.MsgDeleteSandbox, api.SandboxRef{ID: id, Force: true})
			cancel()
		}
	}
}
