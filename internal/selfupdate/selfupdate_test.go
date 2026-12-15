package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestWanted(t *testing.T) {
	cases := []struct {
		agent, server string
		want          bool
	}{
		{"5fca040", "5fca040", false},
		{"5fca040", "a1b2c3d", true},
		{"", "a1b2c3d", true},
		{"dev", "a1b2c3d", true},
		{"5fca040", "dev", false},
		{"5fca040", "", false},
		{"a1b2c3d-dirty", "a1b2c3d", true},
	}
	for _, c := range cases {
		if got := Wanted(c.agent, c.server); got != c.want {
			t.Errorf("Wanted(%q, %q) = %v, want %v", c.agent, c.server, got, c.want)
		}
	}
}

func TestParseInstallArgs(t *testing.T) {
	in, err := ParseInstallArgs([]string{"--version", "abc", "--sha256", "f00", "/usr/local/bin/.ent-agent-update.x"})
	if err != nil {
		t.Fatal(err)
	}
	want := Install{Binary: "/usr/local/bin/.ent-agent-update.x", Version: "abc", SHA256: "f00"}
	if in != want {
		t.Fatalf("got %+v, want %+v", in, want)
	}
	in, err = ParseInstallArgs([]string{"--version", "abc", "--sha256", "f00", "--handover", "/x"})
	if err != nil || !in.Handover || in.Binary != "/x" {
		t.Fatalf("handover flag not parsed: %+v %v", in, err)
	}
	for _, bad := range [][]string{nil, {"/x"}, {"--version", "abc", "/x"}, {"--version", "a", "--sha256", "b"}, {"--bogus"}} {
		if _, err := ParseInstallArgs(bad); err == nil {
			t.Errorf("ParseInstallArgs(%q) accepted bad arguments", bad)
		}
	}
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestInstallVerify(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "ent-agent")
	data := []byte("new agent")
	os.WriteFile(bin, data, 0o755)
	ok := Install{Binary: bin, Version: "v2", SHA256: sum(data)}
	if err := ok.Verify("v2"); err != nil {
		t.Fatalf("valid binary rejected: %v", err)
	}
	upper := ok
	upper.SHA256 = strings.ToUpper(ok.SHA256)
	if err := upper.Verify("v2"); err != nil {
		t.Fatalf("uppercase checksum rejected: %v", err)
	}
	if err := ok.Verify("v1"); err == nil || !strings.Contains(err.Error(), "expected v2") {
		t.Fatalf("version mismatch accepted: %v", err)
	}
	corrupt := ok
	corrupt.SHA256 = sum([]byte("other"))
	if err := corrupt.Verify("v2"); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("checksum mismatch accepted: %v", err)
	}
	missing := ok
	missing.Binary = bin + ".missing"
	if err := missing.Verify("v2"); err == nil {
		t.Fatal("missing binary accepted")
	}
}

func TestParseUnitShow(t *testing.T) {
	cg, pid, err := parseUnitShow([]byte("MainPID=412\nControlGroup=/system.slice/ent-agent.service\n"))
	if err != nil || cg != "/system.slice/ent-agent.service" || pid != 412 {
		t.Fatalf("got %q %d %v", cg, pid, err)
	}
	for _, bad := range []string{"MainPID=1\nControlGroup=\n", "ControlGroup=system.slice\n", "ControlGroup=/system.slice/../x\n", ""} {
		if _, _, err := parseUnitShow([]byte(bad)); err == nil {
			t.Errorf("parseUnitShow(%q) accepted", bad)
		}
	}
}

func TestStrayPIDs(t *testing.T) {
	got := strayPIDs([]byte("412\n500\n\n501\nx\n0\n"), 412)
	if !reflect.DeepEqual(got, []int{500, 501}) {
		t.Fatalf("got %v", got)
	}
	if got := strayPIDs([]byte("412\n"), 412); len(got) != 0 {
		t.Fatalf("main pid treated as stray: %v", got)
	}
}

func TestGroupByOwner(t *testing.T) {
	root := t.TempDir()
	write := func(pid, uid string) {
		dir := filepath.Join(root, pid)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\ttmux\nUid:\t"+uid+"\t"+uid+"\t"+uid+"\t"+uid+"\nGid:\t0\n"), 0o644)
	}
	write("10", "1001")
	write("11", "0")
	write("12", "1001")
	got := groupByOwner([]int{10, 11, 12, 13}, root)
	want := []ownedPIDs{{uid: 0, pids: []int{11}}, {uid: 1001, pids: []int{10, 12}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestTransientScopeArgs(t *testing.T) {
	got := transientScopeArgs("ent-adopted-1001-1.scope", []int{10, 12})
	tail := strings.Join(got[5:], " ")
	want := "ssa(sv)a(sa(sv)) ent-adopted-1001-1.scope fail 4 Description s processes started by ent-agent Slice s ent-sessions.slice CollectMode s inactive-or-failed PIDs au 2 10 12 0"
	if tail != want {
		t.Fatalf("got  %s\nwant %s", tail, want)
	}
}

func TestEnsureLoadAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "load-agent")
	if _, err := EnsureLoadAgent(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing script: got %v, want ErrNotExist", err)
	}
	os.WriteFile(path, []byte("#!/bin/sh\nold\n"), 0o755)
	changed, err := EnsureLoadAgent(path)
	if err != nil || !changed {
		t.Fatalf("first update: changed=%v err=%v", changed, err)
	}
	b, _ := os.ReadFile(path)
	st, _ := os.Stat(path)
	if string(b) != LoadAgentScript || st.Mode().Perm() != 0o755 {
		t.Fatalf("script not written correctly (mode %v)", st.Mode())
	}
	if changed, err := EnsureLoadAgent(path); err != nil || changed {
		t.Fatalf("second update: changed=%v err=%v", changed, err)
	}
}

type bootFixture struct {
	dir, agent, seed, superseded string
	script                       string
}

func newBootFixture(t *testing.T) bootFixture {
	dir := t.TempDir()
	stubs := filepath.Join(dir, "stubs")
	os.MkdirAll(stubs, 0o755)
	for name, body := range map[string]string{
		"blkid":   "echo /dev/fake",
		"mount":   "exit 0",
		"umount":  "exit 0",
		"udevadm": "exit 0",
	} {
		os.WriteFile(filepath.Join(stubs, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	}
	f := bootFixture{
		dir:        dir,
		agent:      filepath.Join(dir, "bin", "ent-agent"),
		seed:       filepath.Join(dir, "run", "seed", "ent-agent"),
		superseded: filepath.Join(dir, "superseded"),
	}
	os.MkdirAll(filepath.Dir(f.agent), 0o755)
	os.MkdirAll(filepath.Dir(f.seed), 0o755)
	script := strings.NewReplacer(
		AgentPath, f.agent,
		SupersededSeedPath, f.superseded,
		"/usr/local/bin/expose", filepath.Join(dir, "bin", "expose"),
		"/run/ent", filepath.Join(dir, "run"),
	).Replace(LoadAgentScript)
	f.script = filepath.Join(dir, "load-agent")
	os.WriteFile(f.script, []byte(script), 0o755)
	return f
}

func (f bootFixture) boot(t *testing.T) string {
	os.Remove(filepath.Join(f.dir, "run", "agent-loaded"))
	cmd := exec.Command("/bin/sh", f.script)
	cmd.Env = []string{"PATH=" + filepath.Join(f.dir, "stubs") + ":/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("load-agent failed: %v\n%s", err, out)
	}
	b, _ := os.ReadFile(f.agent)
	return string(b)
}

func TestLoadAgentNeverDowngradesSelfUpdatedAgent(t *testing.T) {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum not installed")
	}
	f := newBootFixture(t)
	os.WriteFile(f.seed, []byte("agent v1"), 0o755)
	if got := f.boot(t); got != "agent v1" {
		t.Fatalf("first boot installed %q, want the seed agent", got)
	}

	os.WriteFile(f.agent, []byte("agent v2"), 0o755)
	os.WriteFile(f.superseded, []byte(sum([]byte("agent v1"))+"\n"), 0o644)
	if got := f.boot(t); got != "agent v2" {
		t.Fatalf("reboot with a superseded seed installed %q, want the self-updated agent", got)
	}

	os.WriteFile(f.seed, []byte("agent v3"), 0o755)
	if got := f.boot(t); got != "agent v3" {
		t.Fatalf("reboot with a fresh seed installed %q, want the fresh seed", got)
	}

	os.Remove(f.agent)
	os.WriteFile(f.superseded, []byte(sum([]byte("agent v3"))+"\n"), 0o644)
	if got := f.boot(t); got != "agent v3" {
		t.Fatalf("missing agent was not restored from a superseded seed: %q", got)
	}
}

func TestInstallScriptQuotesArguments(t *testing.T) {
	s := InstallScript("v1'x", "abc", false)
	if !strings.Contains(s, `--version 'v1'\''x' --sha256 'abc' "$tmp"`) {
		t.Fatalf("unexpected script:\n%s", s)
	}
	if h := InstallScript("v1", "abc", true); !strings.Contains(h, `--sha256 'abc' --handover "$tmp"`) {
		t.Fatalf("handover flag missing:\n%s", h)
	}
	if !strings.Contains(s, "mktemp /usr/local/bin/.ent-agent-update.") {
		t.Fatalf("temporary file is not next to the agent, so the rename would not be atomic:\n%s", s)
	}
}

func TestEnsureUnitDropIn(t *testing.T) {
	dir := t.TempDir()
	defer func(unit, dropIn string) { UnitPath, UnitDropInPath = unit, dropIn }(UnitPath, UnitDropInPath)
	UnitPath = filepath.Join(dir, "ent-agent.service")
	UnitDropInPath = filepath.Join(dir, "ent-agent.service.d", "10-handover.conf")
	if _, err := EnsureUnitDropIn(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("without the unit: got %v, want ErrNotExist", err)
	}
	os.WriteFile(UnitPath, []byte("[Service]\n"), 0o644)
	os.MkdirAll(filepath.Dir(UnitDropInPath), 0o755)
	os.WriteFile(UnitDropInPath, []byte(UnitDropIn), 0o644)
	if changed, err := EnsureUnitDropIn(); err != nil || changed {
		t.Fatalf("current drop-in rewritten: changed=%v err=%v", changed, err)
	}
	for _, want := range []string{"NotifyAccess=all", "ExecReload=/usr/local/bin/ent-agent signal-handover $MAINPID"} {
		if !strings.Contains(UnitDropIn, want) {
			t.Fatalf("drop-in lacks %q", want)
		}
	}
	if strings.Contains(UnitDropIn, "Type=") {
		t.Fatal("the drop-in must keep Type=simple so older agents that never notify still start")
	}
}

func TestHandoverIsSignalledOnlyToAnAgentThatMarkedItselfReady(t *testing.T) {
	defer func(path string) { HandoverReadyPath = path }(HandoverReadyPath)
	HandoverReadyPath = filepath.Join(t.TempDir(), "run", "agent-handover-ready")
	if HandoverReady(os.Getpid()) {
		t.Fatal("ready without a marker")
	}
	if err := SignalHandover([]string{strconv.Itoa(os.Getpid())}); err == nil {
		t.Fatal("signalled an agent that never marked itself ready")
	}
	if err := MarkHandoverReady(os.Getpid() + 1); err != nil {
		t.Fatal(err)
	}
	if HandoverReady(os.Getpid()) {
		t.Fatal("another process's marker counted for this one")
	}
	if err := MarkHandoverReady(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if !HandoverReady(os.Getpid()) {
		t.Fatal("marked agent not ready")
	}
	if err := SignalHandover([]string{"x"}); err == nil {
		t.Fatal("accepted a non-numeric pid")
	}
}
