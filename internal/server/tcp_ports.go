package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
	"github.com/Askrike/ent/internal/tunnel"
)

const (
	maxTCPPortsPerUser       = 5
	maxTCPConnectionsPerPort = 128
	tcpDialTimeout           = 15 * time.Second
	maxTCPPortRangeSize      = 1000
)

func ParseTCPPorts(spec string) ([]int, error) {
	seen := map[int]bool{}
	var out []int
	for field := range strings.SplitSeq(spec, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		lowStr, highStr, isRange := strings.Cut(field, "-")
		low, err := strconv.Atoi(strings.TrimSpace(lowStr))
		if err != nil {
			return nil, fmt.Errorf("invalid TCP port %q", field)
		}
		high := low
		if isRange {
			if high, err = strconv.Atoi(strings.TrimSpace(highStr)); err != nil {
				return nil, fmt.Errorf("invalid TCP port range %q", field)
			}
		}
		if low < 1 || high > 65535 || low > high {
			return nil, fmt.Errorf("TCP port range %q must lie within 1-65535, low to high", field)
		}
		for p := low; p <= high; p++ {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
		if len(out) > maxTCPPortRangeSize {
			return nil, fmt.Errorf("at most %d public TCP ports", maxTCPPortRangeSize)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (s *Server) tcpHost() string {
	if len(s.cfg.TCPPorts) == 0 {
		return ""
	}
	if s.cfg.TCPHost != "" {
		return s.cfg.TCPHost
	}
	return s.base.Hostname()
}

func (s *Server) tcpAddress(tcpPort int) string {
	if tcpPort == 0 || !slices.Contains(s.cfg.TCPPorts, tcpPort) {
		return ""
	}
	return net.JoinHostPort(s.tcpHost(), strconv.Itoa(tcpPort))
}

func (s *Server) tcpChoices(port int) []int {
	choices := make([]int, 0, len(s.cfg.TCPPorts))
	if slices.Contains(s.cfg.TCPPorts, port) {
		choices = append(choices, port)
	}
	for _, p := range s.cfg.TCPPorts {
		if p != port {
			choices = append(choices, p)
		}
	}
	return choices
}

func (s *Server) checkNewTCPPort(ctx context.Context, rec store.SandboxRecord, port int) error {
	if len(s.cfg.TCPPorts) == 0 {
		return failWith(http.StatusBadRequest, "this ent server has no public TCP ports; its admin turns them on with --tcp-ports (env ENT_TCP_PORTS)")
	}
	if slices.ContainsFunc(rec.Ports, func(p api.Port) bool { return p.Port == port && p.TCPPort > 0 }) {
		return nil
	}
	owned, err := s.store.ListUserSandboxes(ctx, rec.UserID)
	if err != nil {
		return err
	}
	open := 0
	for _, sb := range owned {
		for _, p := range sb.Ports {
			if p.TCPPort > 0 {
				open++
			}
		}
	}
	if open >= maxTCPPortsPerUser {
		return failWith(http.StatusConflict, fmt.Sprintf("your sandboxes already have %d public TCP ports, the most one person can; stop sharing one first with 'ent unhost' or from the dashboard", maxTCPPortsPerUser))
	}
	return nil
}

func (s *Server) assignTCPPort(ctx context.Context, rec store.SandboxRecord, port int) (int, error) {
	if err := s.checkNewTCPPort(ctx, rec, port); err != nil {
		return 0, err
	}
	tcpPort, err := s.store.AssignTCPPort(ctx, rec.ID, port, s.tcpChoices(port))
	if errors.Is(err, store.ErrTCPPortsFull) {
		return 0, failWith(http.StatusConflict, "every public TCP port of this ent server is taken; ask its admin for more with --tcp-ports")
	}
	return tcpPort, err
}

type tcpListeners struct {
	mu     sync.Mutex
	active map[int]int
}

func (t *tcpListeners) acquire(tcpPort int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.active == nil {
		t.active = map[int]int{}
	}
	if t.active[tcpPort] >= maxTCPConnectionsPerPort {
		return false
	}
	t.active[tcpPort]++
	return true
}

func (t *tcpListeners) release(tcpPort int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active[tcpPort]--
}

func (s *Server) listenTCPPorts(ctx context.Context) {
	for _, tcpPort := range s.cfg.TCPPorts {
		ln, err := net.Listen("tcp", ":"+strconv.Itoa(tcpPort))
		if err != nil {
			s.log.Error("public TCP port unavailable", "port", tcpPort, "err", err)
			continue
		}
		go func() {
			<-ctx.Done()
			ln.Close()
		}()
		go s.acceptTCP(ctx, ln, tcpPort)
	}
	if len(s.cfg.TCPPorts) > 0 {
		s.log.Info("public TCP ports listening", "host", s.tcpHost(), "ports", len(s.cfg.TCPPorts))
	}
}

func (s *Server) acceptTCP(ctx context.Context, ln net.Listener, tcpPort int) {
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go s.serveTCP(ctx, c, tcpPort)
	}
}

func (s *Server) serveTCP(ctx context.Context, c net.Conn, tcpPort int) {
	defer c.Close()
	if !s.tcp.acquire(tcpPort) {
		return
	}
	defer s.tcp.release(tcpPort)
	id, port, err := s.store.TCPTarget(ctx, tcpPort)
	if err != nil {
		return
	}
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer s.previewConns.track(id, port, cancel)()
	dialCtx, cancelDial := context.WithTimeout(connCtx, tcpDialTimeout)
	ac, err := s.hub.DialAgent(dialCtx, id, agentproto.Request{Op: agentproto.OpTCP, Port: port, Reattach: true})
	cancelDial()
	if err != nil {
		return
	}
	defer s.activity.hold(id, activityPreview)()
	stop := context.AfterFunc(connCtx, func() {
		c.Close()
		ac.Close()
	})
	defer stop()
	tunnel.Pipe(c, ac)
}
