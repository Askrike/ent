package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPreviewPresentsSameOriginRequestsAsLocal(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "owner", false)
	addSandbox(t, s, owner.ID, "sbdev", "")
	if err := s.store.SetPort(context.Background(), "sbdev", 3000, true); err != nil {
		t.Fatal(err)
	}
	var seen http.Header
	var seenHost string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, seenHost = r.Header.Clone(), r.Host
	}))
	defer backend.Close()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return net.Dial("tcp", backend.Listener.Addr().String())
	}}
	preview := "sbdev-3000.bat.example.com"
	send := func(method, upgrade, origin string) {
		req := httptest.NewRequest(method, "https://"+preview+"/_next/hmr", nil)
		if upgrade != "" {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", upgrade)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		s.servePreview(httptest.NewRecorder(), req, transport, "sbdev", 3000)
	}

	send("GET", "websocket", "https://"+preview)
	if seenHost != "localhost:3000" || seen.Get("Origin") != "http://localhost:3000" || seen.Get("X-Forwarded-Host") != preview {
		t.Fatalf("same-origin websocket: host %q origin %q forwarded %q", seenHost, seen.Get("Origin"), seen.Get("X-Forwarded-Host"))
	}

	send("GET", "websocket", "https://evil.example")
	if seenHost != preview || seen.Get("Origin") != "https://evil.example" {
		t.Fatalf("cross-origin websocket was rewritten: host %q origin %q", seenHost, seen.Get("Origin"))
	}

	send("GET", "", "https://"+preview)
	if seenHost != preview || seen.Get("Origin") != "http://localhost:3000" {
		t.Fatalf("same-origin GET: host %q origin %q", seenHost, seen.Get("Origin"))
	}

	send("POST", "", "https://"+preview)
	if seenHost != preview || seen.Get("Origin") != "https://"+preview {
		t.Fatalf("POST must keep its origin for CSRF checks: host %q origin %q", seenHost, seen.Get("Origin"))
	}
}

func TestDevServerHostEnv(t *testing.T) {
	env := devServerHostEnv("bat.example.com")
	if env["__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS"] != ".bat.example.com" || env["RAILS_DEVELOPMENT_HOSTS"] != ".bat.example.com" {
		t.Fatal(env)
	}
	if devServerHostEnv("") != nil {
		t.Fatal("no preview domain should add nothing")
	}
}
