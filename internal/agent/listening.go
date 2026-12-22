package agent

import (
	"bufio"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Askrike/ent/internal/api"
)

const tcpListenState = "0A"

var infrastructurePorts = map[int]bool{22: true, 53: true, 5037: true, 5555: true, desktopPort: true, 9222: true, 9223: true}

var infrastructureProcesses = map[string]bool{"systemd": true, "systemd-resolve": true, "systemd-resolved": true, "sshd": true, "Xvnc": true, "ent-agent": true, "claude": true}

type socketListener struct {
	port    int
	address net.IP
	inode   string
}

func parseProcNetTCP(r io.Reader) []socketListener {
	var out []socketListener
	sc := bufio.NewScanner(r)
	sc.Scan()
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || f[3] != tcpListenState {
			continue
		}
		addrHex, portHex, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil || port == 0 {
			continue
		}
		ip, ok := decodeProcAddress(addrHex)
		if !ok {
			continue
		}
		out = append(out, socketListener{port: int(port), address: ip, inode: f[9]})
	}
	return out
}

func decodeProcAddress(s string) (net.IP, bool) {
	raw, err := hex.DecodeString(s)
	if err != nil || (len(raw) != net.IPv4len && len(raw) != net.IPv6len) {
		return nil, false
	}
	ip := make(net.IP, len(raw))
	for word := 0; word < len(raw); word += 4 {
		for i := range 4 {
			ip[word+i] = raw[word+3-i]
		}
	}
	return ip, true
}

func portListening(proc string, port int) bool {
	for _, name := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(proc, "net", name))
		if err != nil {
			continue
		}
		sockets := parseProcNetTCP(f)
		f.Close()
		if slices.ContainsFunc(sockets, func(s socketListener) bool { return s.port == port }) {
			return true
		}
	}
	return false
}

func reachableByPreview(ip net.IP) bool {
	return ip.IsUnspecified() || ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback)
}

func listeningPorts(proc string) []api.ListeningPort {
	var sockets []socketListener
	for _, name := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(proc, "net", name))
		if err != nil {
			continue
		}
		sockets = append(sockets, parseProcNetTCP(f)...)
		f.Close()
	}
	owners := socketOwners(proc)
	byPort := map[int]api.ListeningPort{}
	for _, s := range sockets {
		if !reachableByPreview(s.address) || infrastructurePorts[s.port] {
			continue
		}
		p := api.ListeningPort{Port: s.port, Address: s.address.String()}
		if pid, ok := owners[s.inode]; ok {
			p.PID = pid
			p.Process, p.ServesHome = describeProcess(proc, pid)
		}
		if infrastructureProcesses[p.Process] {
			continue
		}
		if prev, ok := byPort[s.port]; ok && (prev.Address == "0.0.0.0" || prev.Address == "::") {
			continue
		}
		byPort[s.port] = p
	}
	out := make([]api.ListeningPort, 0, len(byPort))
	for _, p := range byPort {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b api.ListeningPort) int { return a.Port - b.Port })
	return out
}

func ServesHomeFolder(port int) bool {
	return api.ServesHomeFolder(listeningPorts("/proc"), port)
}

func socketOwners(proc string) map[string]int {
	owners := map[string]int{}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return owners
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		fdDir := filepath.Join(proc, e.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			inode, ok := strings.CutPrefix(target, "socket:[")
			if !ok {
				continue
			}
			inode = strings.TrimSuffix(inode, "]")
			if _, seen := owners[inode]; !seen {
				owners[inode] = pid
			}
		}
	}
	return owners
}

func describeProcess(proc string, pid int) (string, bool) {
	dir := filepath.Join(proc, strconv.Itoa(pid))
	var args []string
	if b, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil {
		args = strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	}
	name := ""
	if len(args) > 0 {
		if argv0 := strings.Fields(args[0]); len(argv0) > 0 {
			name = filepath.Base(argv0[0])
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "comm")); err == nil && name == "" {
		name = strings.TrimSpace(string(b))
	}
	cwd, _ := os.Readlink(filepath.Join(dir, "cwd"))
	return name, isHomeDirectory(cwd) && servesFilesFromCwd(args)
}

var homeDirectoryRe = regexp.MustCompile(`^(/home/[^/]+|/root)/?$`)

func isHomeDirectory(dir string) bool {
	return homeDirectoryRe.MatchString(dir)
}

func servesFilesFromCwd(args []string) bool {
	static := false
	for i, arg := range args {
		switch {
		case arg == "-d" || arg == "--directory" || strings.HasPrefix(arg, "--directory="):
			return false
		case arg == "http.server" || arg == "SimpleHTTPServer":
			static = i > 0 && args[i-1] == "-m"
		}
	}
	return static
}
