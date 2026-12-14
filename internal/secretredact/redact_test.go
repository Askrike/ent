package secretredact

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secret = `Pa55"w<rd>&/ x+y`

func TestStringMasksEveryEncoding(t *testing.T) {
	r := New([]string{secret})
	jsonForm, _ := json.Marshal(secret)
	for _, in := range []string{
		`textbox "Password" [ref=e6]: ` + secret,
		`body: {"password":` + string(jsonForm) + `}`,
		"password=" + url.QueryEscape(secret),
		"/reset/" + url.PathEscape(secret),
		`<input value="Pa55&#34;w&lt;rd&gt;&amp;/ x+y">`,
	} {
		out := r.String(in)
		if strings.Contains(out, "Pa55") || !strings.Contains(out, Mask) {
			t.Errorf("String(%q) = %q, want the secret masked", in, out)
		}
	}
}

func TestShortAndEmptySecretsAreIgnored(t *testing.T) {
	r := New([]string{"", "abc"})
	if !r.Empty() {
		t.Fatal("secrets shorter than four characters must not be masked")
	}
	if got := r.String("abc abc"); got != "abc abc" {
		t.Fatalf("String = %q", got)
	}
}

func TestJSONLineMasksToolResultsAndKeepsImages(t *testing.T) {
	r := New([]string{"hunter2-secret"})
	image := "aHVudGVyMi1zZWNyZXQ=hunter2-secret"
	msg := map[string]any{"jsonrpc": "2.0", "id": 7, "result": map[string]any{"content": []any{
		map[string]any{"type": "text", "text": "### Snapshot\n- textbox \"Password\" [ref=e6]: hunter2-secret\n- link \"a&b\""},
		map[string]any{"type": "image", "mimeType": "image/png", "data": image},
	}}}
	line, _ := json.Marshal(msg)
	out := r.JSONLine(append(line, '\n'))
	if bytes.Contains(bytes.ReplaceAll(out, []byte(image), nil), []byte("hunter2-secret")) {
		t.Fatalf("secret left in %s", out)
	}
	if !bytes.HasSuffix(out, []byte("\n")) || bytes.Count(out, []byte("\n")) != 1 {
		t.Fatalf("JSONLine must keep exactly one trailing newline: %q", out)
	}
	var back struct {
		ID     int `json:"id"`
		Result struct {
			Content []struct {
				Text string `json:"text"`
				Data string `json:"data"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if back.ID != 7 || !strings.Contains(back.Result.Content[0].Text, `[ref=e6]: `+Mask) || !strings.Contains(back.Result.Content[0].Text, `"a&b"`) {
		t.Fatalf("text = %q", back.Result.Content[0].Text)
	}
	if back.Result.Content[1].Data != image {
		t.Fatalf("image data changed to %q", back.Result.Content[1].Data)
	}
}

func TestJSONLineLeavesCleanLinesUntouched(t *testing.T) {
	line := []byte(`{"id":1,  "result":{"text":"a<b"}}` + "\n")
	if got := New([]string{"hunter2-secret"}).JSONLine(line); !bytes.Equal(got, line) {
		t.Fatalf("JSONLine rewrote a clean line: %q", got)
	}
	if got := New(nil).JSONLine(line); !bytes.Equal(got, line) {
		t.Fatalf("JSONLine without secrets rewrote a line: %q", got)
	}
}

func TestJSONLineMasksSecretsInsideEmbeddedJSON(t *testing.T) {
	s := `quote"secret`
	inner, _ := json.Marshal(map[string]string{"password": s})
	line, _ := json.Marshal(map[string]any{"id": 2, "result": map[string]any{"text": "Request body: " + string(inner)}})
	out := New([]string{s}).JSONLine(line)
	if bytes.Contains(out, []byte("secret")) {
		t.Fatalf("secret left in %s", out)
	}
}

func TestProxyMCPMasksEveryServerLine(t *testing.T) {
	server := strings.NewReader(`{"id":1,"result":{"content":[{"type":"text","text":"value: s3cr3t-value"}]}}` + "\n" + `{"method":"notifications/message","params":{"data":"s3cr3t-value"}}`)
	var out bytes.Buffer
	calls := 0
	source := func() []string {
		calls++
		return []string{"s3cr3t-value"}
	}
	if err := ProxyMCP(&out, server, source, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "s3cr3t") || strings.Count(out.String(), Mask) != 2 {
		t.Fatalf("out = %s", out.String())
	}
	if calls != 2 {
		t.Fatalf("secrets were asked for %d times, want once per line", calls)
	}
}

func TestFileScrubberMasksTextFilesOnce(t *testing.T) {
	dir := t.TempDir()
	snapshot := filepath.Join(dir, "page-1.yml")
	picture := filepath.Join(dir, "page-1.png")
	os.WriteFile(snapshot, []byte("- textbox \"Password\" [ref=e6]: s3cr3t-value\n"), 0o644)
	os.WriteFile(picture, []byte("s3cr3t-value"), 0o644)
	f := &FileScrubber{Dirs: []string{dir}}
	f.Scrub(New(nil))
	if b, _ := os.ReadFile(snapshot); !strings.Contains(string(b), "s3cr3t") {
		t.Fatal("an empty redactor must not touch files")
	}
	r := New([]string{"s3cr3t-value"})
	f.Scrub(r)
	if b, _ := os.ReadFile(snapshot); string(b) != "- textbox \"Password\" [ref=e6]: "+Mask+"\n" {
		t.Fatalf("snapshot = %q", b)
	}
	if b, _ := os.ReadFile(picture); string(b) != "s3cr3t-value" {
		t.Fatal("binary files must be left alone")
	}
	later := filepath.Join(dir, "sub", "page-2.md")
	os.MkdirAll(filepath.Dir(later), 0o755)
	os.WriteFile(later, []byte("s3cr3t-value"), 0o644)
	f.Scrub(r)
	if b, _ := os.ReadFile(later); string(b) != Mask {
		t.Fatalf("new file = %q", b)
	}
}

func TestHolderSharesTypedSecretsWithOtherProcesses(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "typed")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	Remember("typed-in-channel")
	Remember("typed-in-channel")
	h, err := Hold(dir)
	if err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "999999999.sock")
	os.WriteFile(stale, nil, 0o600)
	got, err := ask(h.path)
	if err != nil || len(got) != 1 || got[0] != "typed-in-channel" {
		t.Fatalf("ask = %v, %v", got, err)
	}
	if all := Collect(dir); !strings.Contains(strings.Join(all, ","), "typed-in-channel") {
		t.Fatalf("Collect = %v", all)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("Collect must remove sockets nobody listens on")
	}
	h.Close()
	if _, err := os.Stat(h.path); !os.IsNotExist(err) {
		t.Fatal("Close must remove the socket")
	}
}

func TestLineRedactorMasksSecretsSplitAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	l := &lineRedactor{w: &out, r: New([]string{"s3cr3t-value"})}
	l.Write([]byte("- textbox: s3cr"))
	l.Write([]byte("3t-value\n- button"))
	l.Write([]byte(" s3cr3t-value"))
	l.Flush()
	if out.String() != "- textbox: "+Mask+"\n- button "+Mask {
		t.Fatalf("out = %q", out.String())
	}
}

func TestRealBinarySkipsTheShim(t *testing.T) {
	shims, real := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(shims, "agent-browser"), []byte(Shim("agent-browser")), 0o755)
	os.WriteFile(filepath.Join(real, "agent-browser"), []byte("#!/bin/sh\necho real\n"), 0o755)
	t.Setenv("PATH", shims+string(os.PathListSeparator)+real)
	got, err := realBinary("agent-browser")
	if err != nil || got != filepath.Join(real, "agent-browser") {
		t.Fatalf("realBinary = %q, %v", got, err)
	}
	t.Setenv("PATH", shims)
	if _, err := realBinary("agent-browser"); err == nil {
		t.Fatal("a PATH with only the shim must report the command as missing")
	}
}

func TestShimPassesFileDirs(t *testing.T) {
	got := Shim("playwright-cli", ".playwright-cli")
	want := "#!/bin/sh\nexec /usr/local/bin/bat-agent redact-run --files .playwright-cli playwright-cli \"$@\"\n"
	if got != want {
		t.Fatalf("Shim = %q", got)
	}
}

func TestProxyMCPScrubsFilesTheResultLinksTo(t *testing.T) {
	t.Chdir(t.TempDir())
	os.WriteFile("zz-snap.yml", []byte("- textbox \"Password\": s3cr3t-value\n"), 0o644)
	os.MkdirAll(".cache/bat-browser", 0o755)
	os.WriteFile(".cache/bat-browser/console.log", []byte("typed s3cr3t-value\n"), 0o644)
	server := strings.NewReader(`{"id":3,"result":{"content":[{"type":"text","text":"### Snapshot\n- [Snapshot](./zz-snap.yml)\n- New console entries: [log](.cache/bat-browser/console.log#L1-L2)"}]}}` + "\n")
	var out bytes.Buffer
	if err := ProxyMCP(&out, server, func() []string { return []string{"s3cr3t-value"} }, &FileScrubber{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"zz-snap.yml", ".cache/bat-browser/console.log"} {
		if b, _ := os.ReadFile(name); strings.Contains(string(b), "s3cr3t") || !strings.Contains(string(b), Mask) {
			t.Fatalf("%s = %q", name, b)
		}
	}
}
