package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
)

func freeTCPPorts(t *testing.T, n int) []int {
	t.Helper()
	var ports []int
	var held []net.Listener
	for range n {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, ln)
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	for _, ln := range held {
		ln.Close()
	}
	slices.Sort(ports)
	return ports
}

func shareTCP(t *testing.T, s *Server, token, id string, port int) (api.Port, *httptest.ResponseRecorder) {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/v1/sandboxes/"+id+"/ports", strings.NewReader(`{"port":`+strconv.Itoa(port)+`,"tcp":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var p api.Port
	json.NewDecoder(strings.NewReader(rec.Body.String())).Decode(&p)
	return p, rec
}

func echoAgent(t *testing.T, worker *yamux.Session, wantPort int) {
	t.Helper()
	go func() {
		for {
			stream, err := worker.Accept()
			if err != nil {
				return
			}
			go func() {
				defer stream.Close()
				r := bufio.NewReader(stream)
				var hdr api.StreamHeader
				var req agentproto.Request
				if agentproto.ReadJSONLine(r, &hdr) != nil || agentproto.ReadJSONLine(r, &req) != nil {
					return
				}
				if req.Op != agentproto.OpTCP || req.Port != wantPort {
					agentproto.WriteJSONLine(stream, agentproto.Response{Error: "unexpected request"})
					return
				}
				agentproto.WriteJSONLine(stream, agentproto.Response{OK: true})
				io.Copy(stream, r)
			}()
		}
	}()
}

func TestParseTCPPorts(t *testing.T) {
	got, err := ParseTCPPorts(" 25565, 30000-30002,25565 ")
	if err != nil || !slices.Equal(got, []int{25565, 30000, 30001, 30002}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := ParseTCPPorts(""); err != nil || len(got) != 0 {
		t.Fatalf("empty spec: %v, %v", got, err)
	}
	for _, bad := range []string{"abc", "0", "70000", "300-200", "1-5000"} {
		if _, err := ParseTCPPorts(bad); err == nil {
			t.Fatalf("%q should be refused", bad)
		}
	}
}

func TestTCPSharingNeedsTheServerToOfferIt(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	sb := runningSandbox(t, s, alice, "node1")
	_, rec := shareTCP(t, s, userToken(t, s, alice), sb.ID, 25565)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "--tcp-ports") {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func TestTCPSharingPrefersTheSamePortAndKeepsItsAddress(t *testing.T) {
	s := newServerWith(t, Config{TCPPorts: []int{25565, 25566}, TCPHost: "play.example.com"})
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	first := runningSandbox(t, s, alice, "node1")
	second := runningSandbox(t, s, alice, "node1")

	p, rec := shareTCP(t, s, token, first.ID, 25565)
	if rec.Code != http.StatusOK || p.TCPAddress != "play.example.com:25565" || p.Public {
		t.Fatalf("first share: %d %+v", rec.Code, p)
	}
	again, _ := shareTCP(t, s, token, first.ID, 25565)
	if again.TCPAddress != p.TCPAddress {
		t.Fatalf("sharing again moved the address: %q then %q", p.TCPAddress, again.TCPAddress)
	}
	other, _ := shareTCP(t, s, token, second.ID, 25565)
	if other.TCPAddress != "play.example.com:25566" {
		t.Fatalf("second sandbox got %q", other.TCPAddress)
	}
	_, full := shareTCP(t, s, token, second.ID, 8080)
	if full.Code != http.StatusConflict || !strings.Contains(full.Body.String(), "every public TCP port") {
		t.Fatalf("a full pool should say so: %d %s", full.Code, full.Body)
	}
	if ports, _ := s.store.Ports(t.Context(), second.ID); slices.ContainsFunc(ports, func(p api.Port) bool { return p.Port == 8080 }) {
		t.Fatal("a refused TCP share should not leave the port shared over HTTP")
	}

	req := httptest.NewRequest("DELETE", "/api/v1/sandboxes/"+first.ID+"/ports/25565", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if rec := serve(s, req); rec.Code != http.StatusNoContent {
		t.Fatalf("unhost: %d", rec.Code)
	}
	reused, _ := shareTCP(t, s, token, second.ID, 8080)
	if reused.TCPAddress != "play.example.com:25565" {
		t.Fatalf("an unshared TCP port should be free again, got %q", reused.TCPAddress)
	}
}

func TestTCPSharingIsLimitedPerPerson(t *testing.T) {
	s := newServerWith(t, Config{TCPPorts: []int{40000, 40001, 40002, 40003, 40004, 40005, 40006}})
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")
	for i := range maxTCPPortsPerUser {
		if _, rec := shareTCP(t, s, token, sb.ID, 7000+i); rec.Code != http.StatusOK {
			t.Fatalf("share %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if _, rec := shareTCP(t, s, token, sb.ID, 7999); rec.Code != http.StatusConflict {
		t.Fatalf("over the limit: %d %s", rec.Code, rec.Body)
	}
}

func TestTCPSharingKeepsAPublicPreviewPublic(t *testing.T) {
	s := newServerWith(t, Config{TCPPorts: []int{40100}})
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")
	req := httptest.NewRequest("POST", "/api/v1/sandboxes/"+sb.ID+"/ports", strings.NewReader(`{"port":3000,"public":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	if rec := serve(s, req); rec.Code != http.StatusOK {
		t.Fatalf("host: %d", rec.Code)
	}
	p, _ := shareTCP(t, s, token, sb.ID, 3000)
	if !p.Public || p.TCPAddress == "" {
		t.Fatalf("got %+v", p)
	}
}

func TestPublicTCPPortReachesTheSandboxAndClosesWhenUnshared(t *testing.T) {
	ports := freeTCPPorts(t, 1)
	s := newServerWith(t, Config{TCPPorts: ports, TCPHost: "127.0.0.1"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.listenTCPPorts(ctx)
	_, worker, _ := connectWorker(t, s, "node1")
	echoAgent(t, worker, 25565)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")

	unshared, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(ports[0])), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	unshared.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, _ := unshared.Read(make([]byte, 1)); n != 0 {
		t.Fatal("an unassigned TCP port should hang up")
	}
	unshared.Close()

	p, rec := shareTCP(t, s, token, sb.ID, 25565)
	if rec.Code != http.StatusOK {
		t.Fatalf("share: %d %s", rec.Code, rec.Body)
	}
	c, err := net.DialTimeout("tcp", p.TCPAddress, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte("hello minecraft")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len("hello minecraft"))
	if _, err := io.ReadFull(c, got); err != nil || string(got) != "hello minecraft" {
		t.Fatalf("echo: %q %v", got, err)
	}

	req := httptest.NewRequest("DELETE", "/api/v1/sandboxes/"+sb.ID+"/ports/25565", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if rec := serve(s, req); rec.Code != http.StatusNoContent {
		t.Fatalf("unhost: %d", rec.Code)
	}
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatal("unsharing should close open TCP connections")
	}
}

func TestSwitchingAPreviewToPublicKeepsItsTCPConnectionsOpen(t *testing.T) {
	ports := freeTCPPorts(t, 1)
	s := newServerWith(t, Config{TCPPorts: ports, TCPHost: "127.0.0.1"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.listenTCPPorts(ctx)
	_, worker, _ := connectWorker(t, s, "node1")
	echoAgent(t, worker, 25565)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")

	p, rec := shareTCP(t, s, token, sb.ID, 25565)
	if rec.Code != http.StatusOK {
		t.Fatalf("share: %d %s", rec.Code, rec.Body)
	}
	c, err := net.DialTimeout("tcp", p.TCPAddress, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	echo := func(msg string) {
		t.Helper()
		if _, err := c.Write([]byte(msg)); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(msg))
		if _, err := io.ReadFull(c, got); err != nil || string(got) != msg {
			t.Fatalf("echo: %q %v", got, err)
		}
	}
	echo("before")

	req := httptest.NewRequest("POST", "/api/v1/sandboxes/"+sb.ID+"/ports", strings.NewReader(`{"port":25565,"public":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	if rec := serve(s, req); rec.Code != http.StatusOK {
		t.Fatalf("make public: %d %s", rec.Code, rec.Body)
	}
	echo("after")
}
