package agent

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
)

func TestParseProcNetTCPKeepsOnlyListeners(t *testing.T) {
	f, err := os.Open("testdata/proc-net-tcp")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []string
	for _, s := range parseProcNetTCP(f) {
		got = append(got, s.address.String()+":"+strconv.Itoa(s.port)+"#"+s.inode)
	}
	want := []string{"127.0.0.1:9222#8763", "0.0.0.0:22#4535", "127.0.0.53:53#3523", "127.0.0.1:5901#4989", "127.0.0.1:3000#7550", "127.0.0.54:53#3525", "0.0.0.0:8000#7528"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseProcNetTCP6DecodesAddresses(t *testing.T) {
	f, err := os.Open("testdata/proc-net-tcp6")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []string
	for _, s := range parseProcNetTCP(f) {
		got = append(got, "["+s.address.String()+"]:"+strconv.Itoa(s.port))
	}
	want := []string{"[::1]:5901", "[::]:22", "[::]:8080", "[::1]:5173"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

type fakeProcess struct {
	pid     int
	cmdline []string
	comm    string
	cwd     string
	sockets []string
}

func fakeProc(t *testing.T, processes []fakeProcess) string {
	proc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proc, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile("testdata/proc-net-" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proc, "net", name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range processes {
		dir := filepath.Join(proc, strconv.Itoa(p.pid))
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, "cmdline"), []byte(strings.Join(p.cmdline, "\x00")+"\x00"), 0o644)
		os.WriteFile(filepath.Join(dir, "comm"), []byte(p.comm+"\n"), 0o644)
		os.Symlink(p.cwd, filepath.Join(dir, "cwd"))
		os.Symlink("/dev/null", filepath.Join(dir, "fd", "0"))
		for i, inode := range p.sockets {
			os.Symlink("socket:["+inode+"]", filepath.Join(dir, "fd", strconv.Itoa(i+3)))
		}
	}
	return proc
}

func TestListeningPortsSkipsInfrastructureAndNamesProcesses(t *testing.T) {
	proc := fakeProc(t, []fakeProcess{
		{pid: 1, cmdline: []string{"/sbin/init"}, comm: "systemd", cwd: "/", sockets: []string{"4535", "4539"}},
		{pid: 257, cmdline: []string{"/usr/lib/systemd/systemd-resolved"}, comm: "systemd-resolve", cwd: "/", sockets: []string{"3523", "3525"}},
		{pid: 407, cmdline: []string{"/usr/bin/Xvnc", ":1"}, comm: "Xvnc", cwd: "/", sockets: []string{"4989", "4990"}},
		{pid: 876, cmdline: []string{"python3", "-m", "http.server", "8000"}, comm: "python3", cwd: "/home/user", sockets: []string{"7528"}},
		{pid: 878, cmdline: []string{"node", "-e", "server"}, comm: "MainThread", cwd: "/home/user/app", sockets: []string{"7550"}},
		{pid: 880, cmdline: []string{"python3", "-m", "http.server", "5173", "--bind", "::1", "-d", "/tmp"}, comm: "python3", cwd: "/home/user", sockets: []string{"7523"}},
		{pid: 882, cmdline: []string{" "}, comm: "kworker", cwd: "/", sockets: []string{"7531"}},
	})
	got := listeningPorts(proc)
	want := []api.ListeningPort{
		{Port: 3000, Address: "127.0.0.1", Process: "node", PID: 878},
		{Port: 5173, Address: "::1", Process: "python3", PID: 880},
		{Port: 8000, Address: "0.0.0.0", Process: "python3", PID: 876, ServesHome: true},
		{Port: 8080, Address: "::", Process: "kworker", PID: 882},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestListeningPortsPrefersTheWildcardAddress(t *testing.T) {
	proc := t.TempDir()
	os.MkdirAll(filepath.Join(proc, "net"), 0o755)
	header := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	os.WriteFile(filepath.Join(proc, "net", "tcp"), []byte(header+"   0: 0100007F:1F40 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 11 1 0000000000000000 100 0 0 10 0\n"), 0o644)
	os.WriteFile(filepath.Join(proc, "net", "tcp6"), []byte(header+"   0: 00000000000000000000000000000000:1F40 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 12 1 0000000000000000 100 0 0 10 0\n"), 0o644)
	got := listeningPorts(proc)
	if len(got) != 1 || got[0].Address != "::" {
		t.Fatalf("got %+v", got)
	}
}

func TestServesFilesFromCwd(t *testing.T) {
	cases := map[string]bool{
		"python3 -m http.server":                  true,
		"python3 -m http.server 8000 --bind ::":   true,
		"python3 -m http.server -d /tmp":          false,
		"python3 -m http.server --directory=dist": false,
		"python3 app.py":                          false,
		"node server.js http.server":              false,
	}
	for cmd, want := range cases {
		if got := servesFilesFromCwd(strings.Fields(cmd)); got != want {
			t.Errorf("%q: got %v, want %v", cmd, got, want)
		}
	}
}

func TestListeningOp(t *testing.T) {
	addr := startAgent(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, _, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpListening}); err != nil {
		t.Fatal(err)
	}
}

func TestPortListeningReadsSocketTablesWithoutConnecting(t *testing.T) {
	proc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proc, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile(filepath.Join("testdata", "proc-net-"+name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proc, "net", name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !portListening(proc, desktopPort) {
		t.Fatal("desktop port should be listening")
	}
	if portListening(proc, 6000) {
		t.Fatal("port 6000 should not be listening")
	}
	if portListening(t.TempDir(), desktopPort) {
		t.Fatal("missing socket tables should mean nothing is listening")
	}
}

func TestDesktopDialsFromAFreshLoopbackAddressEachTime(t *testing.T) {
	seen := map[string]bool{}
	for range 20 {
		addr := dialerFor("127.0.0.1", desktopPort).LocalAddr.(*net.TCPAddr)
		if !addr.IP.IsLoopback() || addr.IP.Equal(net.IPv4(127, 0, 0, 1)) {
			t.Fatalf("desktop dial local address = %v", addr)
		}
		seen[addr.IP.String()] = true
	}
	if len(seen) < 15 {
		t.Fatalf("expected fresh addresses, got %d distinct of 20", len(seen))
	}
	if got := dialerFor("127.0.0.1", 3000).LocalAddr; got != nil {
		t.Fatalf("other ports should not pin a local address, got %v", got)
	}
}
