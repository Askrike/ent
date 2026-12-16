package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func fixedSizes(t *testing.T) api.SizeList {
	t.Helper()
	sizes, err := api.ParseSizes("small=2/4/51,medium=4/8/51,large=8/16/111,xlarge=16/32/251")
	if err != nil {
		t.Fatal(err)
	}
	return sizes
}

func TestConfiguredSizesReplaceTheBuiltInOnes(t *testing.T) {
	s := newServerWith(t, Config{Sizes: fixedSizes(t)})
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	var names []string
	for _, size := range decode[[]api.Size](t, call(s, "GET", "/api/v1/sizes", token)) {
		names = append(names, size.Name)
		if size.Name == "xlarge" && (size.CPUs != 16 || size.MemoryMB != 32768 || size.DiskGB != 251) {
			t.Fatalf("xlarge %+v", size)
		}
		if size.Default != (size.Name == "medium") {
			t.Fatalf("default %+v", size)
		}
	}
	if strings.Join(names, ",") != "small,medium,large,xlarge" {
		t.Fatalf("sizes %v", names)
	}
	res := callBody(s, "POST", "/api/v1/sandboxes", token, `{"size":"huge"}`)
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "small, medium, large or xlarge") {
		t.Fatalf("unknown size: %d %s", res.Code, res.Body.String())
	}
	if res := callBody(s, "POST", "/api/v1/sandboxes", token, `{"size":"xlarge"}`); res.Code == http.StatusBadRequest {
		t.Fatalf("a configured size was refused: %s", res.Body.String())
	}
}

func TestTheDefaultSizeMustBeOneOfTheConfiguredSizes(t *testing.T) {
	tiny, err := api.ParseSizes("tiny=1/2/20,big=8/16/100")
	if err != nil {
		t.Fatal(err)
	}
	if s := newServerWith(t, Config{Sizes: tiny}); s.cfg.DefaultSize != "tiny" {
		t.Fatalf("default %q, want the first configured size", s.cfg.DefaultSize)
	}
	if s := newServerWith(t, Config{Sizes: tiny, DefaultSize: "big"}); s.cfg.DefaultSize != "big" {
		t.Fatalf("default %q", s.cfg.DefaultSize)
	}
	if _, err := New(Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir(), Addr: ":0", Sizes: tiny, DefaultSize: "medium"}); err == nil || !strings.Contains(err.Error(), "tiny or big") {
		t.Fatalf("a default outside the sizes: %v", err)
	}
	if _, err := New(Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir(), Addr: ":0", Sizes: api.SizeList{{Name: "giant", CPUs: 512, MemoryMB: 4096, DiskGB: 30}}}); err == nil || !strings.Contains(err.Error(), "giant") {
		t.Fatalf("an impossible size: %v", err)
	}
	if s := newTestServer(t); s.cfg.DefaultSize != api.DefaultSize || len(s.cfg.Sizes) != len(api.Sizes) {
		t.Fatalf("without --sizes: default %q sizes %+v", s.cfg.DefaultSize, s.cfg.Sizes)
	}
}

func TestCustomSizesCanBeTurnedOff(t *testing.T) {
	s := newServerWith(t, Config{Sizes: fixedSizes(t), NoCustomSizes: true})
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	for _, body := range []string{`{"cpus":2}`, `{"size":"small","memoryMB":8192}`, `{"diskGB":200}`} {
		res := callBody(s, "POST", "/api/v1/sandboxes", token, body)
		if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "only the sizes small, medium, large and xlarge; custom sizes are turned off") {
			t.Fatalf("%s: %d %s", body, res.Code, res.Body.String())
		}
	}
	if !decode[api.Status](t, call(s, "GET", "/api/v1/status", token)).FixedSizes {
		t.Fatal("status does not say custom sizes are off")
	}
	open := newTestServer(t)
	bob := addUser(t, open, "bob", false)
	bobToken := userToken(t, open, bob)
	if decode[api.Status](t, call(open, "GET", "/api/v1/status", bobToken)).FixedSizes {
		t.Fatal("a default server says custom sizes are off")
	}
	if res := callBody(open, "POST", "/api/v1/sandboxes", bobToken, `{"cpus":2,"memoryMB":4096,"diskGB":30}`); res.Code == http.StatusBadRequest {
		t.Fatalf("a default server refused a custom size: %s", res.Body.String())
	}
}

func TestExistingCustomSandboxesKeepTheirSizeWhenCustomSizesAreOff(t *testing.T) {
	s := newServerWith(t, Config{Sizes: fixedSizes(t), NoCustomSizes: true})
	backing := store.SandboxRecord{Sandbox: api.Sandbox{Size: api.CustomSizeName, CPUs: 6, MemoryMB: 12288, DiskGB: 80}}
	size, err := s.templateSize(backing, api.CreateSandboxRequest{})
	if err != nil || size.Name != api.CustomSizeName || size.CPUs != 6 || size.DiskGB != 80 {
		t.Fatalf("from a custom template: %+v %v", size, err)
	}
	size, err = s.templateSize(backing, api.CreateSandboxRequest{Size: "xlarge"})
	if err != nil || size.Name != "xlarge" || size.CPUs != 16 || size.DiskGB != 251 {
		t.Fatalf("from a custom template at xlarge: %+v %v", size, err)
	}
	if _, err := s.templateSize(backing, api.CreateSandboxRequest{CPUs: 4}); err == nil || !strings.Contains(err.Error(), "custom sizes are turned off") {
		t.Fatalf("a custom size from a template: %v", err)
	}
	if got := sizeOf(store.SandboxRecord{Sandbox: api.Sandbox{Size: api.CustomSizeName, CPUs: 6, MemoryMB: 12288, DiskGB: 80}}); got.CPUs != 6 || got.Name != api.CustomSizeName {
		t.Fatalf("a fork keeps the recorded size: %+v", got)
	}
}
