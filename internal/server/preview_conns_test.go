package server

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"
)

func upgradedThrough(t *testing.T, conns *previewConns, id string, port int) net.Conn {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "Upgrade")
		w.Header().Set("Upgrade", "websocket")
		w.WriteHeader(http.StatusSwitchingProtocols)
		conn, buf, _ := w.(http.Hijacker).Hijack()
		buf.Flush()
		io.Copy(io.Discard, conn)
	}))
	t.Cleanup(upstream.Close)
	target, _ := url.Parse(upstream.URL)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer conns.track(id, port, cancel)()
		httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r.WithContext(ctx))
	}))
	t.Cleanup(front.Close)
	conn, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", res, err)
	}
	return conn
}

func closedWithin(conn net.Conn, d time.Duration) bool {
	conn.SetReadDeadline(time.Now().Add(d))
	_, err := conn.Read(make([]byte, 1))
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return false
	}
	return err != nil
}

func TestUnhostingClosesOpenPreviewConnections(t *testing.T) {
	var conns previewConns
	shared := upgradedThrough(t, &conns, "sbone", 3000)
	other := upgradedThrough(t, &conns, "sbone", 5173)
	conns.closePort("sbone", 3000)
	if !closedWithin(shared, 2*time.Second) {
		t.Fatal("the unhosted port's websocket stayed open")
	}
	if closedWithin(other, 200*time.Millisecond) {
		t.Fatal("another port's websocket was closed too")
	}
	conns.closeSandbox("sbone")
	if !closedWithin(other, 2*time.Second) {
		t.Fatal("deleting the sandbox left its websocket open")
	}
}
