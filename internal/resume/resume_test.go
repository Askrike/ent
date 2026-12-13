package resume

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

type fakeAgent struct {
	t        *testing.T
	registry *Registry
	serve    func(net.Conn)
	legacy   bool
	mu       sync.Mutex
	live     []net.Conn
	refuse   bool
	gone     error
}

func newFakeAgent(t *testing.T, serve func(net.Conn)) *fakeAgent {
	return &fakeAgent{t: t, registry: NewRegistry(time.Second), serve: serve}
}

func (a *fakeAgent) dial(ctx context.Context) (net.Conn, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gone != nil {
		return nil, a.gone
	}
	if a.refuse {
		return nil, errors.New("control plane is restarting")
	}
	client, server := net.Pipe()
	a.live = append(a.live, client, server)
	go a.handle(server)
	return client, nil
}

func (a *fakeAgent) cut() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.live {
		c.Close()
	}
	a.live = nil
}

func (a *fakeAgent) setRefuse(v bool) {
	a.mu.Lock()
	a.refuse = v
	a.mu.Unlock()
}

func (a *fakeAgent) handle(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	var req agentproto.Request
	if agentproto.ReadJSONLine(r, &req) != nil {
		return
	}
	conn := &agentproto.Conn{Conn: c, R: r}
	if req.Op == agentproto.OpResume && a.legacy {
		agentproto.WriteJSONLine(c, agentproto.Response{Error: `unknown op "resume"`})
		return
	}
	if req.Op != agentproto.OpResume {
		a.serve(conn)
		return
	}
	id := req.Resume.ID
	if id == "" {
		var s *Session
		id, s = a.registry.Open()
		go func() {
			defer s.Close()
			a.serve(s)
		}()
	}
	err := a.registry.Serve(id, req.Resume.Received, conn, func(received uint64) error {
		return agentproto.WriteJSONLine(c, agentproto.Response{OK: true, Session: id, Received: received})
	})
	if err == ErrExpired {
		agentproto.WriteJSONLine(c, agentproto.Response{Error: err.Error()})
	}
}

func echo(c net.Conn) {
	io.Copy(c, c)
}

func TestSurvivesRepeatedTransportLoss(t *testing.T) {
	agent := newFakeAgent(t, echo)
	conn, err := Dial(context.Background(), agent.dial)
	if err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 12<<20)
	rand.Read(payload)

	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(15 * time.Millisecond):
				agent.cut()
			}
		}
	}()
	go func() {
		conn.Write(payload)
	}()
	got := make([]byte, len(payload))
	_, err = io.ReadFull(conn, got)
	close(stop)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("echoed bytes differ from what was sent")
	}
	conn.Close()
	select {
	case <-conn.(*Session).Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session did not finish after both sides closed")
	}
}

func TestWaitsOutAControlPlaneRestart(t *testing.T) {
	agent := newFakeAgent(t, echo)
	conn, err := Dial(context.Background(), agent.dial)
	if err != nil {
		t.Fatal(err)
	}
	agent.setRefuse(true)
	agent.cut()
	if _, err := conn.Write([]byte("typed while offline")); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(700*time.Millisecond, func() { agent.setRefuse(false) })
	got := make([]byte, len("typed while offline"))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "typed while offline" {
		t.Fatalf("got %q", got)
	}
	conn.Close()
}

func TestRemoteCloseReachesReader(t *testing.T) {
	agent := newFakeAgent(t, func(c net.Conn) {
		c.Write([]byte("bye"))
	})
	conn, err := Dial(context.Background(), agent.dial)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(conn)
	if err != nil || string(b) != "bye" {
		t.Fatalf("got %q, %v", b, err)
	}
	conn.Close()
	select {
	case <-conn.(*Session).Done():
	case <-time.After(5 * time.Second):
		t.Fatal("session did not finish")
	}
}

func TestExpiredSessionFailsTheReader(t *testing.T) {
	agent := newFakeAgent(t, func(c net.Conn) { io.Copy(io.Discard, c) })
	conn, err := Dial(context.Background(), agent.dial)
	if err != nil {
		t.Fatal(err)
	}
	agent.setRefuse(true)
	agent.cut()
	time.Sleep(1500 * time.Millisecond)
	agent.setRefuse(false)
	done := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrExpired) {
			t.Fatalf("got %v, want %v", err, ErrExpired)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reader never learned the session expired")
	}
}

func TestFallsBackForAgentsWithoutResume(t *testing.T) {
	agent := newFakeAgent(t, echo)
	agent.legacy = true
	conn, err := Dial(context.Background(), agent.dial)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, ok := conn.(*Session); ok {
		t.Fatal("expected a plain connection from a legacy agent")
	}
	go conn.Write([]byte("{\"op\":\"echo\"}\nhi"))
	got := make([]byte, 2)
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "hi" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestStopsReconnectingToASandboxThatIsGone(t *testing.T) {
	agent := newFakeAgent(t, func(c net.Conn) { io.Copy(io.Discard, c) })
	conn, err := Dial(context.Background(), agent.dial)
	if err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("sandbox salty-sloop is stopped")
	agent.mu.Lock()
	agent.gone = Permanent(stopped)
	agent.mu.Unlock()
	agent.cut()
	done := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, stopped) {
			t.Fatalf("got %v, want %v", err, stopped)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("kept reconnecting to a stopped sandbox")
	}
}

func TestTellsTheCallerWhenTheLinkDropsAndReturns(t *testing.T) {
	agent := newFakeAgent(t, echo)
	changes := make(chan bool, 4)
	conn, err := DialWatching(context.Background(), agent.dial, func(up bool) { changes <- up })
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	agent.cut()
	for _, want := range []bool{false, true} {
		select {
		case got := <-changes:
			if got != want {
				t.Fatalf("got up=%v, want %v", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("never told up=%v", want)
		}
	}
}
