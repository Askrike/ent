package server

import (
	"bufio"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func newWebProxyServer(t *testing.T, upstream http.Handler) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	s, err := New(Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir(), Addr: ":0", WebUpstream: up.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	front := httptest.NewServer(s.Handler())
	t.Cleanup(front.Close)
	return front
}

func rawGet(t *testing.T, url string, header map[string]string) *http.Response {
	t.Helper()
	return rawRequest(t, "GET", url, header)
}

func rawRequest(t *testing.T, method, url string, header map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := (&http.Transport{DisableCompression: true}).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func gunzip(t *testing.T, r io.Reader) string {
	t.Helper()
	gz, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestWebProxyCompressesText(t *testing.T) {
	css := strings.Repeat(".card { display: flex; gap: 8px; }\n", 500)
	front := newWebProxyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Content-Length", "17500")
		w.Header().Set("ETag", `"abc"`)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		io.WriteString(w, css)
	}))

	res := rawGet(t, front.URL+"/assets/app.css", map[string]string{"Accept-Encoding": "gzip, deflate, br"})
	if got := res.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content-encoding = %q", got)
	}
	if got := res.Header.Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("vary = %q", got)
	}
	if got := res.Header.Get("ETag"); got != `W/"abc"` {
		t.Fatalf("etag = %q", got)
	}
	if got := res.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("cache-control = %q", got)
	}
	if res.ContentLength >= int64(len(css)) {
		t.Fatalf("content-length %d not smaller than %d", res.ContentLength, len(css))
	}
	if body := gunzip(t, res.Body); body != css {
		t.Fatalf("decompressed body differs: %d bytes", len(body))
	}

	plain := rawGet(t, front.URL+"/assets/app.css", nil)
	if got := plain.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding without accept-encoding = %q", got)
	}
	if got := plain.Header.Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("vary without accept-encoding = %q", got)
	}
	body, _ := io.ReadAll(plain.Body)
	if string(body) != css {
		t.Fatal("plain body differs")
	}

	refused := rawGet(t, front.URL+"/assets/app.css", map[string]string{"Accept-Encoding": "gzip;q=0, br"})
	if got := refused.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("content-encoding with gzip;q=0 = %q", got)
	}

	head := rawRequest(t, "HEAD", front.URL+"/assets/app.css", map[string]string{"Accept-Encoding": "gzip"})
	if got := head.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("head content-encoding = %q", got)
	}
	if got := head.Header.Get("Content-Length"); got != "" {
		t.Fatalf("head content-length = %q", got)
	}
}

func TestWebProxySkipsUncompressibleResponses(t *testing.T) {
	big := strings.Repeat("x", 4096)
	front := newWebProxyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/small.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Header().Set("Content-Length", "11")
			io.WriteString(w, "let a = 1;\n")
		case "/icon.png":
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, big)
		case "/encoded.js":
			w.Header().Set("Content-Type", "text/javascript")
			w.Header().Set("Content-Encoding", "br")
			io.WriteString(w, big)
		}
	}))
	for _, path := range []string{"/small.js", "/icon.png", "/encoded.js"} {
		res := rawGet(t, front.URL+path, map[string]string{"Accept-Encoding": "gzip"})
		if got := res.Header.Get("Content-Encoding"); got == "gzip" {
			t.Errorf("%s was gzipped", path)
		}
	}
}

func TestWebProxyStreamsCompressedHTML(t *testing.T) {
	release := make(chan struct{})
	front := newWebProxyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<!doctype html><title>shell</title>\n")
		w.(http.Flusher).Flush()
		<-release
		io.WriteString(w, "<p>rest</p>\n")
	}))
	defer close(release)

	res := rawGet(t, front.URL+"/sessions", map[string]string{"Accept-Encoding": "gzip"})
	if got := res.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content-encoding = %q", got)
	}
	gz, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(gz).ReadString('\n')
		line <- s
	}()
	select {
	case got := <-line:
		if got != "<!doctype html><title>shell</title>\n" {
			t.Fatalf("first chunk = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first chunk was buffered")
	}
}

func TestCompressWebLeavesAPIStreamsAlone(t *testing.T) {
	release := make(chan struct{})
	handler := compressWeb(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, strings.Repeat(" ", 2048)+"{\"type\":\"ready\"}\n")
		w.(http.Flusher).Flush()
		<-release
	}))
	srv := httptest.NewServer(handler)
	defer srv.Close()
	defer close(release)

	res := rawGet(t, srv.URL+"/api/v1/events", map[string]string{"Accept-Encoding": "gzip"})
	if got := res.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("api content-encoding = %q", got)
	}
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(res.Body).ReadString('\n')
		line <- s
	}()
	select {
	case got := <-line:
		if !strings.HasSuffix(got, "{\"type\":\"ready\"}\n") {
			t.Fatalf("first event = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("api stream was buffered")
	}
}

func TestWebProxyEventStreamNotCompressed(t *testing.T) {
	release := make(chan struct{})
	front := newWebProxyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+strings.Repeat("a", 2048)+"\n\n")
		w.(http.Flusher).Flush()
		<-release
	}))
	defer close(release)

	res := rawGet(t, front.URL+"/live", map[string]string{"Accept-Encoding": "gzip"})
	if got := res.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("event stream content-encoding = %q", got)
	}
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(res.Body).ReadString('\n')
		line <- s
	}()
	select {
	case got := <-line:
		if !strings.HasPrefix(got, "data: aaa") {
			t.Fatalf("first event = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event stream was buffered")
	}
}

func TestWebProxyWebSocketUpgradeNotCompressed(t *testing.T) {
	front := newWebProxyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, msg, err := c.Read(r.Context())
		if err != nil {
			return
		}
		c.Write(r.Context(), typ, msg)
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := http.Header{"Accept-Encoding": {"gzip"}}
	c, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if got := res.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("upgrade content-encoding = %q", got)
	}
	if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(msg) != "ping" {
		t.Fatalf("echo = %q", msg)
	}
}

func TestAcceptsGzip(t *testing.T) {
	cases := map[string]bool{
		"":                  false,
		"gzip":              true,
		"br, gzip":          true,
		"GZIP;q=0.5":        true,
		"gzip;q=0":          false,
		"gzip; q=0.0, br":   false,
		"*":                 true,
		"identity":          false,
		"deflate, br, zstd": false,
	}
	for header, want := range cases {
		if got := acceptsGzip(header); got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", header, got, want)
		}
	}
}

func TestCompressAPIGzipsJSONButNotEventStreams(t *testing.T) {
	handler := compressAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/events" {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		io.WriteString(w, "["+strings.Repeat(`{"name":"session"},`, 200)+"{}]")
	}))
	srv := httptest.NewServer(handler)
	defer srv.Close()

	res := rawGet(t, srv.URL+"/api/v1/sessions", map[string]string{"Accept-Encoding": "gzip"})
	if got := res.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("api json content-encoding = %q", got)
	}
	if body := gunzip(t, res.Body); !strings.HasPrefix(body, `[{"name":"session"}`) {
		t.Fatalf("body = %.40q", body)
	}
	for path, header := range map[string]map[string]string{
		"/api/v1/events":   {"Accept-Encoding": "gzip"},
		"/api/v1/sessions": {},
		"/sessions":        {"Accept-Encoding": "gzip"},
	} {
		res := rawGet(t, srv.URL+path, header)
		if got := res.Header.Get("Content-Encoding"); got != "" {
			t.Fatalf("%s %v content-encoding = %q", path, header, got)
		}
		res.Body.Close()
	}
}

func TestDashboardStartingPageReloadsItself(t *testing.T) {
	up := httptest.NewServer(http.NotFoundHandler())
	upstream := up.URL
	up.Close()
	s, err := New(Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir(), Addr: ":0", WebUpstream: upstream})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	front := httptest.NewServer(s.Handler())
	t.Cleanup(front.Close)

	resp := rawGet(t, front.URL+"/sandboxes", nil)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("got %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if !strings.Contains(string(body), `http-equiv="refresh"`) || !strings.Contains(string(body), "Dashboard is starting") {
		t.Fatalf("page does not reload itself: %s", body)
	}
}

func TestCompressAPIGzipsTranscriptStreamsEventByEvent(t *testing.T) {
	release := make(chan struct{})
	handler := compressAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+strings.Repeat("line ", 400)+"\n\n")
		w.(http.Flusher).Flush()
		<-release
	}))
	srv := httptest.NewServer(handler)
	defer srv.Close()
	defer close(release)

	for _, path := range []string{"/api/v1/sandboxes/sb1/sessions/abc/events", "/api/v1/shared/tok/events"} {
		res := rawGet(t, srv.URL+path+"?tail=200", map[string]string{"Accept-Encoding": "gzip"})
		if got := res.Header.Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("%s content-encoding = %q", path, got)
		}
		gz, err := gzip.NewReader(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		line := make(chan string, 1)
		go func() {
			s, _ := bufio.NewReader(gz).ReadString('\n')
			line <- s
		}()
		select {
		case got := <-line:
			if !strings.HasPrefix(got, "data: line line") {
				t.Fatalf("%s first event = %.40q", path, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the first event was buffered", path)
		}
		res.Body.Close()
	}
	res := rawGet(t, srv.URL+"/api/v1/events", map[string]string{"Accept-Encoding": "gzip"})
	if got := res.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("live events content-encoding = %q", got)
	}
	res.Body.Close()
}
