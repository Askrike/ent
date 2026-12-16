package agent

import (
	"bytes"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/agentproto"
)

func startAgent(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go New().Serve(ln)
	return ln.Addr().String()
}

func currentUser(t *testing.T) string {
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}

func TestExecStreamsOutputAndExitCode(t *testing.T) {
	addr := startAgent(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var out, errOut bytes.Buffer
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: "cat; echo oops >&2; exit 3", User: currentUser(t), Cwd: "/tmp"}, agentproto.ExecIO{
		Stdin:  strings.NewReader("hello from stdin\n"),
		Stdout: &out,
		Stderr: &errOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
	if !strings.Contains(out.String(), "hello from stdin") {
		t.Fatalf("stdout = %q", out.String())
	}
	if !strings.Contains(errOut.String(), "oops") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestExecTTY(t *testing.T) {
	addr := startAgent(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var out bytes.Buffer
	code, err := agentproto.RunExec(conn, agentproto.Exec{Cmd: []string{"/bin/sh", "-c", "tty >/dev/null && stty size"}, User: currentUser(t), Cwd: "/tmp", TTY: true, Rows: 33, Cols: 101}, agentproto.ExecIO{Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 || !strings.Contains(out.String(), "33 101") {
		t.Fatalf("code=%d out=%q", code, out.String())
	}
}

func TestTCPForward(t *testing.T) {
	addr := startAgent(t)
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		c, err := echo.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 5)
		c.Read(buf)
		c.Write(bytes.ToUpper(buf))
		c.Close()
	}()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ac, _, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpTCP, Port: echo.Addr().(*net.TCPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	ac.Write([]byte("hello"))
	buf := make([]byte, 5)
	if _, err := ac.Read(buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "HELLO" {
		t.Fatalf("got %q", buf)
	}
}

func TestMergeJSON(t *testing.T) {
	got := mergeJSON(map[string]any{"a": 1.0, "nested": map[string]any{"keep": true}}, map[string]any{"b": 2.0, "nested": map[string]any{"add": "x"}})
	nested := got["nested"].(map[string]any)
	if got["a"] != 1.0 || got["b"] != 2.0 || nested["keep"] != true || nested["add"] != "x" {
		t.Fatalf("unexpected merge: %v", got)
	}
}

func TestParseBootParams(t *testing.T) {
	p, err := ParseBootParams("root=/dev/vda1 rw quiet ent.ip=10.77.0.5/16 ent.gw=10.77.0.1 ent.dns=1.1.1.1,8.8.8.8 ent.hostname=jolly-junk\n")
	if err != nil {
		t.Fatal(err)
	}
	if p.Address != "10.77.0.5/16" || p.Gateway != "10.77.0.1" || p.Hostname != "jolly-junk" || len(p.DNS) != 2 {
		t.Fatalf("unexpected params: %+v", p)
	}
	unit := p.NetworkUnit()
	for _, want := range []string{"Name=eth0", "Address=10.77.0.5/16", "Gateway=10.77.0.1", "DNS=1.1.1.1", "DNS=8.8.8.8"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("network unit misses %q:\n%s", want, unit)
		}
	}
	if _, err := ParseBootParams("root=/dev/vda1 quiet"); err == nil {
		t.Fatal("expected an error without ent.ip")
	}
	if _, err := ParseBootParams("ent.ip=nonsense"); err == nil {
		t.Fatal("expected an error for an invalid address")
	}
}

func TestHostsWithName(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1 localhost\n::1 ip6-localhost\n":                "127.0.0.1 localhost\n127.0.1.1 box\n::1 ip6-localhost\n",
		"127.0.0.1 localhost\n127.0.1.1 old\n::1 ip6-localhost\n": "127.0.0.1 localhost\n127.0.1.1 box\n::1 ip6-localhost\n",
		"":                                     "127.0.0.1 localhost\n127.0.1.1 box\n",
		"127.0.0.1 localhost\n127.0.1.1 box\n": "127.0.0.1 localhost\n127.0.1.1 box\n",
	}
	for in, want := range cases {
		if got := string(hostsWithName([]byte(in), "box")); got != want {
			t.Errorf("hostsWithName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRepoOwnerAndName(t *testing.T) {
	cases := map[string][2]string{"anforsm/mumis.git": {"anforsm", "mumis"}, "/askrike/app": {"askrike", "app"}, "": {"", ""}, "solo": {"solo", ""}, "acme/tool.git/info/refs": {"acme", "tool"}}
	for in, want := range cases {
		if owner, name := repoOwnerAndName(in); owner != want[0] || name != want[1] {
			t.Errorf("repoOwnerAndName(%q) = %q %q, want %q", in, owner, name, want)
		}
	}
}

func TestMergeJSONDeletesNull(t *testing.T) {
	dst := map[string]any{"mcpServers": map[string]any{"browser": map[string]any{"command": "x"}, "mine": "keep"}}
	got := mergeJSON(dst, map[string]any{"mcpServers": map[string]any{"browser": nil}})
	servers := got["mcpServers"].(map[string]any)
	if _, ok := servers["browser"]; ok || servers["mine"] != "keep" {
		t.Fatalf("unexpected merge result %v", servers)
	}
}

func TestMergeJSONNeverWritesNullIntoANewObject(t *testing.T) {
	got := mergeJSON(map[string]any{}, map[string]any{"mcpServers": map[string]any{"removed": nil, "ent": map[string]any{"command": "x"}}})
	servers := got["mcpServers"].(map[string]any)
	if _, ok := servers["removed"]; ok || servers["ent"] == nil {
		t.Fatalf("unexpected merge result %v", servers)
	}
}

func TestTakeOverIdentityResetsOnlyOnce(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "etc/ssh"), 0o755)
	os.WriteFile(filepath.Join(root, "etc/ssh/ssh_host_ed25519_key"), []byte("source key"), 0o600)
	os.WriteFile(filepath.Join(root, "etc/machine-id"), []byte("source\n"), 0o444)
	os.MkdirAll(filepath.Join(root, "home/user/.config/ent-chrome"), 0o755)
	os.Symlink("night-a-837", filepath.Join(root, "home/user/.config/ent-chrome/SingletonLock"))
	os.MkdirAll(filepath.Join(root, "home/user/.claude/sessions"), 0o755)
	os.WriteFile(filepath.Join(root, "home/user/.claude/sessions/4242.json"), []byte(`{"status":"busy"}`), 0o600)
	if err := takeOverIdentity(root, "sbfork"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "home/user/.claude/sessions/4242.json")); !os.IsNotExist(err) {
		t.Fatal("the source's live Claude session file survived")
	}
	if _, err := os.Lstat(filepath.Join(root, "home/user/.config/ent-chrome/SingletonLock")); !os.IsNotExist(err) {
		t.Fatal("the source's Chrome profile lock survived")
	}
	if _, err := os.Stat(filepath.Join(root, "etc/ssh/ssh_host_ed25519_key")); !os.IsNotExist(err) {
		t.Fatal("the source's host key survived")
	}
	first, _ := os.ReadFile(filepath.Join(root, "etc/machine-id"))
	if len(first) != 33 || string(first) == "source\n" {
		t.Fatalf("machine id %q", first)
	}
	os.WriteFile(filepath.Join(root, "etc/ssh/ssh_host_ed25519_key"), []byte("fork key"), 0o600)
	if err := takeOverIdentity(root, "sbfork"); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(filepath.Join(root, "etc/machine-id"))
	key, _ := os.ReadFile(filepath.Join(root, "etc/ssh/ssh_host_ed25519_key"))
	if string(again) != string(first) || string(key) != "fork key" {
		t.Fatal("identity changed again on a later boot")
	}
}

func TestMkdirAllOwnedCreatesEveryMissingFolder(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "a", "b", "c", "SKILL.md")
	if err := mkdirAllOwned(filepath.Dir(file), os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"a", "a/b", "a/b/c"} {
		info, err := os.Stat(filepath.Join(root, dir))
		if err != nil || !info.IsDir() {
			t.Fatalf("%s was not created: %v", dir, err)
		}
	}
	if err := mkdirAllOwned(filepath.Dir(file), os.Getuid(), os.Getgid()); err != nil {
		t.Fatalf("existing folders: %v", err)
	}
}

func TestRenameMovesTheRunningChromeLockToTheNewHostname(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "home/user/.config/ent-chrome")
	other := filepath.Join(root, "home/user/.config/google-chrome")
	os.MkdirAll(profile, 0o755)
	os.MkdirAll(other, 0o755)
	os.Symlink("old-name-1016", filepath.Join(profile, "SingletonLock"))
	os.Symlink("elsewhere-77", filepath.Join(other, "SingletonLock"))
	moveChromeLocksToHost(root, "old-name", "new-name")
	if target, _ := os.Readlink(filepath.Join(profile, "SingletonLock")); target != "new-name-1016" {
		t.Fatalf("lock points at %q", target)
	}
	if target, _ := os.Readlink(filepath.Join(other, "SingletonLock")); target != "elsewhere-77" {
		t.Fatalf("an unrelated lock changed to %q", target)
	}
}

func TestBootReleasesChromeLocksLeftUnderAnotherHostname(t *testing.T) {
	root := t.TempDir()
	renamed := filepath.Join(root, "home/user/.config/ent-chrome")
	same := filepath.Join(root, "home/user/.config/google-chrome")
	os.MkdirAll(renamed, 0o755)
	os.MkdirAll(same, 0o755)
	for _, name := range []string{"SingletonLock", "SingletonCookie", "SingletonSocket"} {
		os.Symlink("x", filepath.Join(renamed, name))
	}
	os.Remove(filepath.Join(renamed, "SingletonLock"))
	os.Symlink("old-name-1016", filepath.Join(renamed, "SingletonLock"))
	os.Symlink("new-name-51", filepath.Join(same, "SingletonLock"))
	releaseChromeLocksFromOtherHosts(root, "new-name")
	for _, name := range []string{"SingletonLock", "SingletonCookie", "SingletonSocket"} {
		if _, err := os.Lstat(filepath.Join(renamed, name)); !os.IsNotExist(err) {
			t.Fatalf("%s from the old hostname survived", name)
		}
	}
	if _, err := os.Lstat(filepath.Join(same, "SingletonLock")); err != nil {
		t.Fatal("a lock under the current hostname was removed")
	}
}
