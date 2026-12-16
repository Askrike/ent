package server

import (
	"archive/tar"
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
)

type backupWorker struct {
	restored chan api.SandboxSpec
	files    chan []string
}

func attachBackupWorker(t *testing.T, s *Server, nodeID string) *backupWorker {
	t.Helper()
	c, sess, ctrl := connectWorker(t, s, nodeID)
	bw := &backupWorker{restored: make(chan api.SandboxSpec, 4), files: make(chan []string, 4)}
	go func() {
		for {
			var m api.WorkerMessage
			if agentproto.ReadJSONLine(ctrl, &m) != nil {
				return
			}
			go s.handleWorkerMessage(c, api.WorkerMessage{ID: m.ID, Type: api.MsgResult})
		}
	}()
	go func() {
		for {
			stream, err := sess.Accept()
			if err != nil {
				return
			}
			go bw.serve(stream)
		}
	}()
	return bw
}

func (bw *backupWorker) serve(stream net.Conn) {
	defer stream.Close()
	r := bufio.NewReader(stream)
	var hdr api.StreamHeader
	if agentproto.ReadJSONLine(r, &hdr) != nil {
		return
	}
	switch {
	case hdr.Export != "" && hdr.Layers:
		agentproto.WriteJSONLine(stream, api.WorkerMessage{Type: api.MsgResult})
		tw := tar.NewWriter(stream)
		writeTarFile(tw, "manifest.json", []byte(`{"diskGB":40,"layers":true,"forkOf":"sbother"}`))
		writeTarFile(tw, "disk.qcow2.sparse", []byte("disk of "+hdr.Export))
		tw.Close()
	case hdr.Import != nil:
		tr := tar.NewReader(r)
		var names []string
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			body, _ := io.ReadAll(tr)
			names = append(names, h.Name+"="+string(body))
		}
		bw.files <- names
		bw.restored <- *hdr.Import
		agentproto.WriteJSONLine(stream, api.WorkerMessage{Type: api.MsgResult})
	}
}

func writeTarFile(tw *tar.Writer, name string, body []byte) {
	tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body))})
	tw.Write(body)
}

func TestABackupDownloadsAndRestoresAsANewSandbox(t *testing.T) {
	s := newTestServer(t)
	features := append(allFeatures, api.FeatureLayers)
	registerWorker(t, s, "w1", "", 32768, features...)
	bw := attachBackupWorker(t, s, "w1")
	stopped := placedSandbox(t, s, "w1", api.SandboxStopped, 4096)
	owner, _ := s.store.User(t.Context(), stopped.UserID)
	auth := "Bearer " + userToken(t, s, owner)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+stopped.ID+"/backup", nil)
	req.Header.Set("Authorization", auth)
	got := httptest.NewRecorder()
	s.Handler().ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Fatalf("backup answered %d: %s", got.Code, got.Body)
	}
	backup := got.Body.Bytes()
	if _, busy := s.backups.Load(stopped.ID); busy {
		t.Fatal("the sandbox still counts as backing up after the download")
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/restore?name=restored-one", bytes.NewReader(backup))
	req.Header.Set("Authorization", auth)
	got = httptest.NewRecorder()
	s.Handler().ServeHTTP(got, req)
	if got.Code != http.StatusCreated {
		t.Fatalf("restore answered %d: %s", got.Code, got.Body)
	}
	var sb api.Sandbox
	json.Unmarshal(got.Body.Bytes(), &sb)
	if sb.Name != "restored-one" || sb.State != api.SandboxStopped || sb.DiskGB < 40 {
		t.Fatalf("restored sandbox is %+v, want a stopped restored-one with at least the backup's 40 GB", sb)
	}
	spec := <-bw.restored
	if !spec.Restore || spec.ID != sb.ID {
		t.Fatalf("the worker was asked for %+v, want a restore of %s", spec, sb.ID)
	}
	files := <-bw.files
	if len(files) != 2 || files[1] != "disk.qcow2.sparse=disk of "+stopped.ID {
		t.Fatalf("the worker received %v", files)
	}
	if bytes.Contains([]byte(files[0]), []byte("sbother")) {
		t.Fatalf("the restored manifest still names another sandbox: %s", files[0])
	}
}

func TestRestoreRefusesFilesThatAreNotBackups(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "w1", "", 32768, append(allFeatures, api.FeatureLayers)...)
	attachBackupWorker(t, s, "w1")
	owner := addUser(t, s, "restorer", false)
	auth := "Bearer " + userToken(t, s, owner)
	var odd bytes.Buffer
	zw, _ := zstd.NewWriter(&odd)
	tw := tar.NewWriter(zw)
	writeTarFile(tw, "manifest.json", []byte(`{"diskGB":10,"layers":true}`))
	writeTarFile(tw, "../../etc/passwd", []byte("nope"))
	tw.Close()
	zw.Close()
	for name, body := range map[string][]byte{"plain text": []byte("hello"), "stray file": odd.Bytes()} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/restore", bytes.NewReader(body))
		req.Header.Set("Authorization", auth)
		got := httptest.NewRecorder()
		s.Handler().ServeHTTP(got, req)
		if got.Code < 400 {
			t.Fatalf("%s was restored: %d %s", name, got.Code, got.Body)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if all, _ := s.store.ListSandboxes(t.Context(), owner.ID); len(all) != 0 {
		t.Fatalf("a refused restore left %d sandboxes behind", len(all))
	}
}

func TestADownloadingBackupHoldsOffStartsAndDeletes(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "w1", "", 32768, append(allFeatures, api.FeatureLayers)...)
	connectWorker(t, s, "w1")
	stopped := placedSandbox(t, s, "w1", api.SandboxStopped, 4096)
	s.backups.Store(stopped.ID, struct{}{})
	if _, _, err := s.startSandbox(t.Context(), stopped); err == nil {
		t.Fatal("a sandbox started while its backup was downloading")
	}
	owner, _ := s.store.User(t.Context(), stopped.UserID)
	if code := doJSON(t, s, http.MethodDelete, "/api/v1/sandboxes/"+stopped.ID, map[string]string{"Authorization": "Bearer " + userToken(t, s, owner)}, nil, nil); code != http.StatusConflict {
		t.Fatalf("delete during a backup answered %d, want 409", code)
	}
}
