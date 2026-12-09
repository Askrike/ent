package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
)

func TestUploadFileName(t *testing.T) {
	for in, want := range map[string]string{
		"":                                      "file",
		"Screenshot 2026-12-09 at 10.00.00.png": "Screenshot-2026-12-09-at-10.00.00.png",
		"../../etc/passwd":                      "passwd",
		`C:\Users\me\notes.txt`:                 "notes.txt",
		"..":                                    "file",
		"rapport  (1).pdf":                      "rapport-1-.pdf",
		"$(rm -rf ~).sh":                        "rm-rf-.sh",
		"bild-åäö.jpg":                          "bild-.jpg",
		".env":                                  "env",
	} {
		if got := uploadFileName(in); got != want {
			t.Fatalf("uploadFileName(%q) = %q; want %q", in, got, want)
		}
	}
	long := uploadFileName(strings.Repeat("a", 300) + ".png")
	if len(long) != uploadNameLimit || !strings.HasSuffix(long, ".png") {
		t.Fatalf("long name %q", long)
	}
}

func TestUploadScriptQuotesPath(t *testing.T) {
	script := uploadScript("/home/user/.bat/uploads/x/it's.png")
	if !strings.Contains(script, `cat > '/home/user/.bat/uploads/x/it'\''s.png'`) {
		t.Fatalf("unquoted path in %q", script)
	}
}

func TestUploadContentType(t *testing.T) {
	for name, want := range map[string]string{"a.png": "image/png", "b.JPG": "image/jpeg", "c.svg": "application/octet-stream", "d.html": "application/octet-stream", "e.csv": "application/octet-stream"} {
		if got, _ := uploadContentType(name); got != want {
			t.Fatalf("uploadContentType(%q) = %q; want %q", name, got, want)
		}
	}
}

func TestUploadDirPattern(t *testing.T) {
	for dir, want := range map[string]bool{"20261209-135113-62bc28": true, "..": false, "20261209-135113-62bc28/..": false, "x": false} {
		if uploadDirPattern.MatchString(dir) != want {
			t.Fatalf("uploadDirPattern(%q) != %v", dir, want)
		}
	}
}

type execCall struct {
	exec  agentproto.Exec
	stdin []byte
}

func attachFileWorker(t *testing.T, s *Server, nodeID string, stdout []byte) chan execCall {
	t.Helper()
	_, worker, _ := connectWorker(t, s, nodeID)
	calls := make(chan execCall, 8)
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
				var stdin bytes.Buffer
				for {
					kind, payload, err := agentproto.ReadFrame(r)
					if err != nil {
						return
					}
					if kind == agentproto.FrameStdin {
						stdin.Write(payload)
					}
					if kind == agentproto.FrameCloseStdin {
						break
					}
				}
				calls <- execCall{exec: *req.Exec, stdin: stdin.Bytes()}
				frames := agentproto.NewFrameWriter(stream)
				if len(stdout) > 0 {
					frames.Write(agentproto.FrameStdout, stdout)
				}
				frames.WriteJSON(agentproto.FrameExit, agentproto.ExitStatus{})
				io.Copy(io.Discard, r)
			}()
		}
	}()
	return calls
}

func TestUploadWritesTheBodyIntoTheSandbox(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	calls := attachFileWorker(t, s, "node1", nil)
	rec := runningSandbox(t, s, alice, "node1")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	body := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0}, 200000)
	req, _ := http.NewRequest("POST", srv.URL+"/api/v1/sandboxes/"+rec.ID+"/uploads?name="+url.QueryEscape("Screen Shot 1.png"), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+userToken(t, s, alice))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out api.Upload
	json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("status %d", res.StatusCode)
	}
	if !regexp.MustCompile(`^/home/user/\.bat/uploads/[0-9]{8}-[0-9]{6}-[0-9a-f]{6}/Screen-Shot-1\.png$`).MatchString(out.Path) || out.Size != len(body) {
		t.Fatalf("unexpected upload %+v", out)
	}
	call := <-calls
	if call.exec.User != "user" || !strings.Contains(call.exec.Shell, "cat > "+shellQuote(out.Path)) {
		t.Fatalf("unexpected exec %+v", call.exec)
	}
	if !bytes.Equal(call.stdin, body) {
		t.Fatalf("sandbox received %d bytes, want %d", len(call.stdin), len(body))
	}
}

func TestUploadsAreServedBackOnlyFromTheUploadFolder(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)
	png := []byte("\x89PNG fake image")
	calls := attachFileWorker(t, s, "node1", png)
	rec := runningSandbox(t, s, alice, "node1")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	get := func(user api.User, path string) *http.Response {
		req, _ := http.NewRequest("GET", srv.URL+"/api/v1/sandboxes/"+rec.ID+"/uploads/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+userToken(t, s, user))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}

	res := get(alice, "20261209-135113-62bc28/shot.png")
	got, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || !bytes.Equal(got, png) {
		t.Fatalf("image: status %d type %q body %q", res.StatusCode, res.Header.Get("Content-Type"), got)
	}
	if call := <-calls; call.exec.Shell != "cat -- '/home/user/.bat/uploads/20261209-135113-62bc28/shot.png'" {
		t.Fatalf("unexpected exec %q", call.exec.Shell)
	}
	if res := get(alice, "20261209-135113-62bc28/page.html"); res.Header.Get("Content-Disposition") == "" || res.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("html should download, got %q %q", res.Header.Get("Content-Type"), res.Header.Get("Content-Disposition"))
	}
	<-calls
	for _, path := range []string{"..%2F..%2F.ssh/id_rsa", "20261209-135113-62bc28/..%2Fx", "20261209-135113-62bc28/.env", "x/shot.png"} {
		if res := get(alice, path); res.StatusCode != http.StatusBadRequest && res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status %d", path, res.StatusCode)
		}
	}
	if res := get(bob, "20261209-135113-62bc28/shot.png"); res.StatusCode == 200 {
		t.Fatal("another user read the upload")
	}
	select {
	case call := <-calls:
		t.Fatalf("a rejected request reached the sandbox: %q", call.exec.Shell)
	default:
	}
}
