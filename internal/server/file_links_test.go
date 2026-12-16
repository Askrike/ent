package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type fakeSandboxFile struct {
	body string
	dir  bool
}

func attachFileServingWorker(t *testing.T, s *Server, nodeID string, files map[string]fakeSandboxFile) chan agentproto.Exec {
	t.Helper()
	_, worker, _ := connectWorker(t, s, nodeID)
	calls := make(chan agentproto.Exec, 32)
	answer := func(exec agentproto.Exec) (string, int) {
		for name, file := range files {
			quoted := shellQuote(name)
			switch {
			case exec.Shell == fileStatScript(name):
				if file.dir {
					return "", 5
				}
				return fmt.Sprintf("%d 1765000000\ntext/plain\n", len(file.body)), 0
			case exec.Shell == "exec cat -- "+quoted:
				return file.body, 0
			case strings.HasPrefix(exec.Shell, "tail -c +") && strings.Contains(exec.Shell, quoted):
				var from, length int
				fmt.Sscanf(exec.Shell, "tail -c +%d -- "+quoted+" | head -c %d", &from, &length)
				return file.body[from-1 : from-1+length], 0
			}
		}
		if strings.Contains(exec.Shell, "[ -e ") {
			return "", 4
		}
		return "", 1
	}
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
				if agentproto.ReadJSONLine(r, &hdr) != nil || agentproto.ReadJSONLine(r, &req) != nil || req.Exec == nil {
					return
				}
				agentproto.WriteJSONLine(stream, agentproto.Response{OK: true})
				calls <- *req.Exec
				out, code := answer(*req.Exec)
				frames := agentproto.NewFrameWriter(stream)
				if out != "" {
					frames.Write(agentproto.FrameStdout, []byte(out))
				}
				frames.WriteJSON(agentproto.FrameExit, agentproto.ExitStatus{Code: code})
				io.Copy(io.Discard, r)
			}()
		}
	}()
	return calls
}

func shareSandboxFile(t *testing.T, s *Server, sandboxID, file string) (int, api.FileLink, string) {
	t.Helper()
	body, _ := json.Marshal(api.FileLinkRequest{Path: file})
	req := httptest.NewRequest("POST", "/api/v1/meta/files", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer nodetoken")
	req.Header.Set(api.HeaderSandbox, sandboxID)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var link api.FileLink
	json.Unmarshal(rec.Body.Bytes(), &link)
	return rec.Code, link, rec.Body.String()
}

func fileLinkSetup(t *testing.T) (*Server, store.SandboxRecord, chan agentproto.Exec) {
	t.Helper()
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	rec := runningSandbox(t, s, alice, "node")
	calls := attachFileServingWorker(t, s, "node", map[string]fakeSandboxFile{
		"/home/user/out/report v2.txt": {body: "hello from the sandbox\n"},
		"/home/user/project":           {dir: true},
	})
	return s, rec, calls
}

func TestSharingAFileGivesALinkThatDownloadsItWithoutSigningIn(t *testing.T) {
	s, rec, calls := fileLinkSetup(t)
	code, link, raw := shareSandboxFile(t, s, rec.ID, "/home/user/out/report v2.txt")
	if code != http.StatusCreated {
		t.Fatalf("share: %d %s", code, raw)
	}
	if !strings.HasPrefix(link.URL, "https://ent.example.com/files/") || !strings.HasSuffix(link.URL, "/report%20v2.txt") {
		t.Fatalf("unexpected url %q", link.URL)
	}
	if link.Name != "report v2.txt" || link.Size != 23 || link.State != api.FileReady || link.SandboxName != rec.Name {
		t.Fatalf("unexpected link %+v", link)
	}
	if until := time.Until(link.ExpiresAt); until < 6*24*time.Hour || until > 8*24*time.Hour {
		t.Fatalf("link should last about a week, expires in %s", until)
	}
	if call := <-calls; call.User != "user" {
		t.Fatalf("files must be read as the sandbox user, got %q", call.User)
	}

	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	path := strings.TrimPrefix(link.URL, "https://ent.example.com")
	res, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || string(body) != "hello from the sandbox\n" {
		t.Fatalf("download: %d %q", res.StatusCode, body)
	}
	if got := res.Header.Get("Content-Disposition"); got != `attachment; filename="report v2.txt"` {
		t.Fatalf("content disposition %q", got)
	}
	if res.Header.Get("Content-Length") != "23" || res.Header.Get("Accept-Ranges") != "bytes" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("headers %v", res.Header)
	}

	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	req.Header.Set("Range", "bytes=11-14")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusPartialContent || string(body) != "the " || res.Header.Get("Content-Range") != "bytes 11-14/23" {
		t.Fatalf("range: %d %q %q", res.StatusCode, body, res.Header.Get("Content-Range"))
	}

	res, err = http.Get(srv.URL + "/api/v1/files/" + strings.Split(path, "/")[2])
	if err != nil {
		t.Fatal(err)
	}
	var info api.FileLink
	json.NewDecoder(res.Body).Decode(&info)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || info.State != api.FileReady || info.Size != 23 || !strings.HasPrefix(info.ContentType, "text/plain") {
		t.Fatalf("info: %d %+v", res.StatusCode, info)
	}
}

func TestBrowsersOpeningAFileLinkGetThePreviewPage(t *testing.T) {
	s, rec, _ := fileLinkSetup(t)
	_, link, _ := shareSandboxFile(t, s, rec.ID, "/home/user/out/report v2.txt")
	var served []string
	s.web = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served = append(served, r.URL.Path)
		io.WriteString(w, "<html>preview</html>")
	})
	path := strings.TrimPrefix(link.URL, "https://ent.example.com")

	page := httptest.NewRequest("GET", path, nil)
	page.Header.Set("Sec-Fetch-Dest", "document")
	out := httptest.NewRecorder()
	s.Handler().ServeHTTP(out, page)
	if out.Body.String() != "<html>preview</html>" || len(served) != 1 {
		t.Fatalf("navigation should render the dashboard page, got %q", out.Body)
	}

	download := httptest.NewRequest("GET", path+"?download", nil)
	download.Header.Set("Sec-Fetch-Dest", "document")
	out = httptest.NewRecorder()
	s.Handler().ServeHTTP(out, download)
	if out.Body.String() != "hello from the sandbox\n" || len(served) != 1 {
		t.Fatalf("?download should send the bytes, got %q", out.Body)
	}
}

func TestSharingRejectsFoldersAndMissingFiles(t *testing.T) {
	s, rec, _ := fileLinkSetup(t)
	code, _, raw := shareSandboxFile(t, s, rec.ID, "/home/user/project")
	var refusal struct{ Error string }
	json.Unmarshal([]byte(raw), &refusal)
	if code != http.StatusBadRequest || !strings.HasSuffix(refusal.Error, "tar czf '/tmp/project.tar.gz' -C '/home/user' 'project' && share '/tmp/project.tar.gz'") {
		t.Fatalf("folder: %d %s", code, raw)
	}
	code, _, raw = shareSandboxFile(t, s, rec.ID, "/home/user/nope.txt")
	if code != http.StatusNotFound || !strings.Contains(raw, "no such file") {
		t.Fatalf("missing: %d %s", code, raw)
	}
	code, _, _ = shareSandboxFile(t, s, rec.ID, "relative.txt")
	if code != http.StatusBadRequest {
		t.Fatalf("relative path: %d", code)
	}
}

func TestFileLinksStopWorkingWhenExpiredUnknownOrStopped(t *testing.T) {
	s, rec, _ := fileLinkSetup(t)
	now := time.Now().UTC()
	expired := store.FileLink{ID: strings.Repeat("a", 32), SandboxID: rec.ID, Path: "/home/user/out/report v2.txt", CreatedAt: now.Add(-8 * 24 * time.Hour), ExpiresAt: now.Add(-time.Minute)}
	if err := s.store.PutFileLink(t.Context(), expired); err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		s.Handler().ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		return out
	}
	if out := get("/files/" + expired.ID + "/x"); out.Code != http.StatusGone || !strings.Contains(out.Body.String(), "expired") {
		t.Fatalf("expired: %d %s", out.Code, out.Body)
	}
	if out := get("/files/" + strings.Repeat("b", 32) + "/x"); out.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", out.Code)
	}
	if out := get("/files/../../etc/passwd"); out.Code == http.StatusOK {
		t.Fatalf("traversal answered 200: %s", out.Body)
	}

	_, link, _ := shareSandboxFile(t, s, rec.ID, "/home/user/out/report v2.txt")
	if err := s.store.SetSandboxState(t.Context(), rec.ID, api.SandboxStopped, nil, ""); err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(link.URL, "https://ent.example.com")
	if out := get(path); out.Code != http.StatusServiceUnavailable || !strings.Contains(out.Body.String(), "stopped") {
		t.Fatalf("stopped: %d %s", out.Code, out.Body)
	}
	var info api.FileLink
	out := get("/api/v1/files/" + strings.Split(path, "/")[2])
	json.Unmarshal(out.Body.Bytes(), &info)
	if info.State != api.FileStopped || info.Name != "report v2.txt" {
		t.Fatalf("stopped info: %+v", info)
	}
}

func TestParseByteRange(t *testing.T) {
	cases := []struct {
		header               string
		start, length        int64
		partial, satisfiable bool
	}{
		{"", 0, 100, false, true},
		{"bytes=0-9", 0, 10, true, true},
		{"bytes=90-", 90, 10, true, true},
		{"bytes=-5", 95, 5, true, true},
		{"bytes=-500", 0, 100, true, true},
		{"bytes=50-1000", 50, 50, true, true},
		{"bytes=100-", 0, 0, false, false},
		{"bytes=0-1,5-6", 0, 100, false, true},
		{"items=0-5", 0, 100, false, true},
		{"bytes=9-3", 0, 100, false, true},
	}
	for _, c := range cases {
		start, length, partial, satisfiable := parseByteRange(c.header, 100)
		if start != c.start || length != c.length || partial != c.partial || satisfiable != c.satisfiable {
			t.Fatalf("%q: got %d %d %v %v", c.header, start, length, partial, satisfiable)
		}
	}
}

func TestSharedFileType(t *testing.T) {
	for _, name := range []string{"app.ts", "main.go", "README.md", "Makefile"} {
		if got := sharedFileType(name, "text/plain"); !textualType(got) {
			t.Fatalf("%s sniffed as text came out as %q", name, got)
		}
	}
	for _, c := range []struct{ name, sniffed, want string }{
		{"photo.png", "image/png", "image/png"},
		{"notes", "text/plain", "text/plain; charset=utf-8"},
		{"blob", "", "application/octet-stream"},
		{"data.json", "application/json", "application/json"},
		{"clip.mp4", "video/mp4", "video/mp4"},
	} {
		if got := sharedFileType(c.name, c.sniffed); got != c.want {
			t.Fatalf("sharedFileType(%q, %q) = %q; want %q", c.name, c.sniffed, got, c.want)
		}
	}
}
