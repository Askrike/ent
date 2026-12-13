package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func refusal(t *testing.T, s *Server, token, body string) api.Error {
	t.Helper()
	res := callBody(s, "POST", "/api/v1/sandboxes", token, body)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d %s, want a capacity refusal", res.Code, res.Body.String())
	}
	var e api.Error
	if err := json.Unmarshal(res.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestCapacityRefusalNamesTheLargestSizeThatFitsUpToTheRequest(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 8192, allFeatures...)
	registerWorker(t, s, "b", "", 6144, allFeatures...)
	connectWorker(t, s, "a")
	connectWorker(t, s, "b")
	placedSandbox(t, s, "a", api.SandboxRunning, 2700)
	token := userToken(t, s, addUser(t, s, "asker", false))

	e := refusal(t, s, token, `{"cpus":4,"memoryMB":8192,"diskGB":40}`)
	want := api.Size{Name: "custom", CPUs: 4, MemoryMB: 5120, DiskGB: 40}
	if e.Fits == nil || *e.Fits != want {
		t.Fatalf("fits = %+v, want %+v (%s)", e.Fits, want, e.Error)
	}

	e = refusal(t, s, token, `{"cpus":40,"memoryMB":4096,"diskGB":20}`)
	want = api.Size{Name: "custom", CPUs: 32, MemoryMB: 4096, DiskGB: 20}
	if e.Fits == nil || *e.Fits != want {
		t.Fatalf("when only vCPUs are short, fits = %+v, want %+v (%s)", e.Fits, want, e.Error)
	}
}

func TestCapacityRefusalSuggestsNothingWhenNoSizeFits(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 4096, allFeatures...)
	connectWorker(t, s, "a")
	placedSandbox(t, s, "a", api.SandboxRunning, 2500)
	token := userToken(t, s, addUser(t, s, "asker", false))
	if e := refusal(t, s, token, `{"size":"medium"}`); e.Fits != nil {
		t.Fatalf("fits = %+v with only 572 MB free", e.Fits)
	}
}

func TestCapacityRefusalForAPickedWorkerSuggestsNoSizeWhenAnotherWorkerHasRoom(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "small", "", 4096, allFeatures...)
	registerWorker(t, s, "big", "", 32768, allFeatures...)
	connectWorker(t, s, "small")
	connectWorker(t, s, "big")
	token := userToken(t, s, addUser(t, s, "asker", false))
	e := refusal(t, s, token, `{"cpus":2,"memoryMB":8192,"diskGB":30,"node":"worker-small"}`)
	if e.Fits != nil {
		t.Fatalf("fits = %+v, but worker-big has room for the full size: %s", e.Fits, e.Error)
	}
}
