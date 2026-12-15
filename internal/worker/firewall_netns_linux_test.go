package worker

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type netnsLab struct {
	t      *testing.T
	prefix string
}

func (l netnsLab) ns(name string) string { return l.prefix + name }

func (l netnsLab) run(ns string, args ...string) error {
	full := append([]string{"netns", "exec", l.ns(ns)}, args...)
	out, err := exec.Command("ip", full...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (l netnsLab) must(ns string, args ...string) {
	l.t.Helper()
	if err := l.run(ns, args...); err != nil {
		l.t.Fatal(err)
	}
}

func (l netnsLab) mustHost(args ...string) {
	l.t.Helper()
	if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
		l.t.Fatalf("ip %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

func (l netnsLab) reaches(ns, addr string) bool {
	return l.run(ns, "ping", "-c", "1", "-W", "1", addr) == nil
}

func (l netnsLab) connects(ns, addr string, port int) bool {
	return l.run(ns, "timeout", "2", "bash", "-c", fmt.Sprintf("</dev/tcp/%s/%d", addr, port)) == nil
}

func skipUnlessRequired(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("ENT_REQUIRE_NETNS_TEST") == "1" {
		t.Fatalf(format, args...)
	}
	t.Skipf(format, args...)
}

func requireNetnsLab(t *testing.T) netnsLab {
	if os.Geteuid() != 0 {
		skipUnlessRequired(t, "needs root to build network namespaces; CI runs it with sudo")
	}
	for _, bin := range []string{"ip", "nft", "ping", "python3", "timeout", "bash"} {
		if _, err := exec.LookPath(bin); err != nil {
			skipUnlessRequired(t, "%s is not installed", bin)
		}
	}
	l := netnsLab{t: t, prefix: fmt.Sprintf("bfw%d", os.Getpid()%10000)}
	for _, name := range []string{"host", "sb1", "sb2", "net"} {
		if out, err := exec.Command("ip", "netns", "add", l.ns(name)).CombinedOutput(); err != nil {
			skipUnlessRequired(t, "cannot create network namespaces here: %v: %s", err, out)
		}
		name := name
		t.Cleanup(func() { exec.Command("ip", "netns", "del", l.ns(name)).Run() })
	}
	if err := l.run("host", "nft", "list", "ruleset"); err != nil {
		skipUnlessRequired(t, "nftables is not usable here: %v", err)
	}
	return l
}

func TestFirewallNetnsKeepsSandboxesOffLocalNetworks(t *testing.T) {
	l := requireNetnsLab(t)
	n, err := ParseNetwork("10.77.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	l.must("host", "ip", "link", "add", BridgeName, "type", "bridge")
	l.must("host", "ip", "addr", "add", "10.77.0.1/24", "dev", BridgeName)
	l.must("host", "ip", "link", "set", BridgeName, "up")
	l.must("host", "sysctl", "-qw", "net.ipv4.ip_forward=1")

	sandboxes := []struct{ ns, tap, ip, mac string }{
		{"sb1", "bt00000001", "10.77.0.10", "52:54:00:00:00:01"},
		{"sb2", "bt00000002", "10.77.0.11", "52:54:00:00:00:02"},
	}
	for _, sb := range sandboxes {
		l.mustHost("link", "add", sb.tap, "netns", l.ns("host"), "type", "veth", "peer", "name", "eth0", "netns", l.ns(sb.ns))
		l.must("host", "ip", "link", "set", sb.tap, "master", BridgeName)
		l.must("host", "ip", "link", "set", sb.tap, "up")
		l.must(sb.ns, "ip", "link", "set", "eth0", "address", sb.mac)
		l.must(sb.ns, "ip", "addr", "add", sb.ip+"/24", "dev", "eth0")
		l.must(sb.ns, "ip", "link", "set", "eth0", "up")
		l.must(sb.ns, "ip", "link", "set", "lo", "up")
		l.must(sb.ns, "ip", "route", "add", "default", "via", "10.77.0.1")
	}

	l.mustHost("link", "add", "up0", "netns", l.ns("host"), "type", "veth", "peer", "name", "lan0", "netns", l.ns("net"))
	l.must("host", "ip", "addr", "add", "192.168.1.2/24", "dev", "up0")
	l.must("host", "ip", "link", "set", "up0", "up")
	l.must("host", "ip", "route", "add", "default", "via", "192.168.1.1")
	l.must("net", "ip", "addr", "add", "192.168.1.1/24", "dev", "lan0")
	l.must("net", "ip", "addr", "add", "192.168.1.50/24", "dev", "lan0")
	l.must("net", "ip", "addr", "add", "203.0.113.7/24", "dev", "lan0")
	l.must("net", "ip", "link", "set", "lan0", "up")
	l.must("net", "ip", "link", "set", "lo", "up")
	l.must("net", "ip", "route", "add", "10.77.0.0/24", "via", "192.168.1.2")

	rules := n.firewallRules([]string{"192.168.1.1/32"}, []int{25, 465})
	cmd := exec.Command("ip", "netns", "exec", l.ns("host"), "nft", "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("load rules: %v: %s", err, out)
	}
	for _, sb := range sandboxes {
		l.must("host", "nft", "add", "element", "bridge", "ent_guard", "macs", tapAddress(sb.tap, sb.mac))
		l.must("host", "nft", "add", "element", "bridge", "ent_guard", "addrs", tapAddress(sb.tap, sb.ip))
	}

	listen := func(ns, addr string, port int) {
		script := fmt.Sprintf("import socket,time\ns=socket.socket()\ns.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)\ns.bind(('%s',%d))\ns.listen(16)\nwhile True:\n    c,_=s.accept()\n    c.close()\n", addr, port)
		c := exec.Command("ip", "netns", "exec", l.ns(ns), "python3", "-c", script)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	}
	listen("host", "0.0.0.0", 22)
	listen("host", "10.77.0.1", 7777)
	listen("net", "0.0.0.0", 80)
	listen("net", "0.0.0.0", 25)
	listen("net", "0.0.0.0", 587)
	time.Sleep(500 * time.Millisecond)

	if !l.reaches("sb1", "203.0.113.7") || !l.connects("sb1", "203.0.113.7", 80) {
		t.Error("a sandbox cannot reach the internet")
	}
	if l.reaches("sb1", "192.168.1.50") || l.connects("sb1", "192.168.1.50", 80) {
		t.Error("a sandbox reached a machine on the local network")
	}
	if !l.connects("sb1", "192.168.1.1", 80) {
		t.Error("ENT_SANDBOX_ALLOW_NETS did not let a sandbox reach an allowed address")
	}
	if l.reaches("sb1", "10.77.0.11") {
		t.Error("a sandbox reached another sandbox")
	}
	if l.connects("sb1", "10.77.0.1", 22) || l.connects("sb1", "192.168.1.2", 22) {
		t.Error("a sandbox reached a service on the worker host")
	}
	if !l.connects("sb1", "10.77.0.1", 7777) {
		t.Error("a sandbox cannot reach the metadata port")
	}

	if l.connects("sb1", "203.0.113.7", 25) {
		t.Error("a sandbox connected to a blocked port on the internet")
	}
	if l.connects("sb1", "192.168.1.1", 25) {
		t.Error("a sandbox connected to a blocked port on an allowed address")
	}
	if !l.connects("sb1", "203.0.113.7", 587) {
		t.Error("a port that is not blocked is unreachable")
	}
	updatePorts := func(ports []int) {
		update := exec.Command("ip", "netns", "exec", l.ns("host"), "nft", "-f", "-")
		update.Stdin = strings.NewReader(blockedPortsUpdate(ports))
		if out, err := update.CombinedOutput(); err != nil {
			t.Fatalf("update blocked ports: %v: %s", err, out)
		}
	}
	updatePorts([]int{587})
	if !l.connects("sb1", "203.0.113.7", 25) {
		t.Error("unblocking a port did not take effect on a running sandbox")
	}
	if l.connects("sb1", "203.0.113.7", 587) {
		t.Error("blocking a port did not take effect on a running sandbox")
	}
	updatePorts(nil)
	if !l.connects("sb1", "203.0.113.7", 587) {
		t.Error("clearing the blocked ports left a port blocked")
	}
	updatePorts([]int{25, 465})

	l.must("sb1", "ip", "addr", "flush", "dev", "eth0")
	l.must("sb1", "ip", "addr", "add", "10.77.0.11/24", "dev", "eth0")
	l.must("sb1", "ip", "route", "add", "default", "via", "10.77.0.1")
	if l.reaches("sb1", "203.0.113.7") {
		t.Error("a sandbox using another sandbox's IP address got through")
	}
	l.must("sb1", "ip", "addr", "flush", "dev", "eth0")
	l.must("sb1", "ip", "addr", "add", "10.77.0.10/24", "dev", "eth0")
	l.must("sb1", "ip", "route", "add", "default", "via", "10.77.0.1")
	l.must("sb1", "ip", "link", "set", "eth0", "address", "52:54:00:00:00:02")
	l.must("sb1", "ip", "neigh", "flush", "all")
	l.must("host", "ip", "neigh", "flush", "dev", BridgeName)
	if l.reaches("sb1", "203.0.113.7") {
		t.Error("a sandbox using another sandbox's MAC address got through")
	}
}
