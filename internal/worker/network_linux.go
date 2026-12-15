package worker

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type Network struct {
	Subnet  *net.IPNet
	Gateway net.IP
	Prefix  int
}

func ParseNetwork(cidr string) (Network, error) {
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		return Network{}, err
	}
	ip4 := n.IP.To4()
	if ip4 == nil {
		return Network{}, fmt.Errorf("subnet must be IPv4: %s", cidr)
	}
	ones, _ := n.Mask.Size()
	if ones > 24 {
		return Network{}, fmt.Errorf("subnet %s is too small; use /24 or larger", cidr)
	}
	gw := make(net.IP, 4)
	copy(gw, ip4)
	gw[3]++
	return Network{Subnet: n, Gateway: gw, Prefix: ones}, nil
}

func (n Network) Nth(i int) net.IP {
	base := n.Subnet.IP.To4()
	v := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	v += uint32(i)
	return net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v)).To4()
}

func (n Network) Size() int {
	ones, bits := n.Subnet.Mask.Size()
	return 1 << (bits - ones)
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func runInput(input, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func linkExists(name string) bool {
	_, err := net.InterfaceByName(name)
	return err == nil
}

const networkdConfigDir = "/etc/systemd/network"

func networkdUnmanagedBridge() string {
	return fmt.Sprintf("[Match]\nName=%s\n\n[Link]\nUnmanaged=yes\n", BridgeName)
}

func networkdUnmanagedPath(dir string) string {
	return filepath.Join(dir, "00-"+BridgeName+"-unmanaged.network")
}

func writeNetworkdUnmanagedBridge(dir string) (bool, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return false, nil
	}
	path := networkdUnmanagedPath(dir)
	want := []byte(networkdUnmanagedBridge())
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, want) {
		return false, nil
	}
	if err := os.WriteFile(path, want, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func keepBridgeFromNetworkd() error {
	changed, err := writeNetworkdUnmanagedBridge(networkdConfigDir)
	if errors.Is(err, syscall.EROFS) || errors.Is(err, os.ErrPermission) {
		return nil
	}
	if err != nil || !changed {
		return err
	}
	if _, err := exec.LookPath("networkctl"); err == nil {
		_ = run("networkctl", "reload")
	}
	return nil
}

func (n Network) Setup(blockedPorts []int) error {
	if err := enableForwarding(); err != nil {
		return err
	}
	if err := keepBridgeFromNetworkd(); err != nil {
		return fmt.Errorf("keep %s away from systemd-networkd: %w", BridgeName, err)
	}
	if !linkExists(BridgeName) {
		if err := run("ip", "link", "add", BridgeName, "type", "bridge"); err != nil {
			return err
		}
	}
	addr := fmt.Sprintf("%s/%d", n.Gateway, n.Prefix)
	out, _ := exec.Command("ip", "-4", "addr", "show", "dev", BridgeName).Output()
	if !bytes.Contains(out, []byte(addr)) {
		if err := run("ip", "addr", "add", addr, "dev", BridgeName); err != nil {
			return err
		}
	}
	if err := run("ip", "link", "set", BridgeName, "up"); err != nil {
		return err
	}
	if err := n.firewall(blockedPorts); err != nil {
		return err
	}
	n.dockerCompat()
	return nil
}

var sandboxBlockedNets = []string{
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"224.0.0.0/3",
}

func sandboxAllowedNets() ([]string, error) {
	var nets []string
	for _, field := range strings.FieldsFunc(os.Getenv("ENT_SANDBOX_ALLOW_NETS"), func(r rune) bool { return r == ',' || r == ' ' }) {
		_, n, err := net.ParseCIDR(field)
		if err != nil {
			if ip := net.ParseIP(field).To4(); ip != nil {
				nets = append(nets, ip.String()+"/32")
				continue
			}
			return nil, fmt.Errorf("ENT_SANDBOX_ALLOW_NETS: %q is not an IPv4 address or CIDR", field)
		}
		if n.IP.To4() == nil {
			return nil, fmt.Errorf("ENT_SANDBOX_ALLOW_NETS: %q is not IPv4", field)
		}
		nets = append(nets, n.String())
	}
	return nets, nil
}

func (n Network) firewall(blockedPorts []int) error {
	allowed, err := sandboxAllowedNets()
	if err != nil {
		return err
	}
	exec.Command("nft", "delete", "table", "inet", "ent").Run()
	exec.Command("nft", "delete", "table", "ip", "entnat").Run()
	exec.Command("nft", "delete", "table", "bridge", "ent_guard").Run()
	return runInput(n.firewallRules(allowed, blockedPorts), "nft", "-f", "-")
}

const blockedPortsSet = "blocked_tcp_ports"

func portList(ports []int) string {
	parts := make([]string, len(ports))
	for i, port := range ports {
		parts[i] = strconv.Itoa(port)
	}
	return strings.Join(parts, ", ")
}

func blockedPortsElements(ports []int) string {
	if len(ports) == 0 {
		return ""
	}
	return fmt.Sprintf("\n\t\telements = { %s }", portList(ports))
}

func blockedPortsUpdate(ports []int) string {
	script := fmt.Sprintf("flush set inet ent %s\n", blockedPortsSet)
	if len(ports) > 0 {
		script += fmt.Sprintf("add element inet ent %s { %s }\n", blockedPortsSet, portList(ports))
	}
	return script
}

func setBlockedPorts(ports []int) error {
	return runInput(blockedPortsUpdate(ports), "nft", "-f", "-")
}

func (n Network) firewallRules(allowed []string, blockedPorts []int) string {
	allowRule := ""
	if len(allowed) > 0 {
		allowRule = fmt.Sprintf("\n\t\tiifname \"%s\" ip daddr { %s } accept", BridgeName, strings.Join(allowed, ", "))
	}
	return fmt.Sprintf(`table bridge ent_guard {
	set addrs {
		type ifname . ipv4_addr
	}
	set macs {
		type ifname . ether_addr
	}
	chain prerouting {
		type filter hook prerouting priority -300; policy accept;
		iifname "bt*" ether type != { ip, arp, ip6 } drop
		iifname "bt*" iifname . ether saddr != @macs drop
		iifname "bt*" ether type ip iifname . ip saddr != @addrs drop
		iifname "bt*" ether type arp iifname . arp saddr ip != @addrs drop
		iifname "bt*" ether type arp iifname . arp saddr ether != @macs drop
	}
	chain forward {
		type filter hook forward priority 0; policy accept;
		iifname "bt*" oifname "bt*" drop
	}
}
table inet ent {
	set %[7]s {
		type inet_service%[8]s
	}
	chain input {
		type filter hook input priority -10; policy accept;
		iifname "%[1]s" ct state established,related accept
		iifname "%[1]s" ip daddr %[2]s tcp dport %[3]d accept
		iifname "%[1]s" ip daddr %[2]s icmp type echo-request accept
		iifname "%[1]s" drop
	}
	chain forward {
		type filter hook forward priority -10; policy accept;
		iifname "%[1]s" oifname "%[1]s" drop
		iifname "%[1]s" meta nfproto ipv6 drop
		iifname "%[1]s" tcp dport @%[7]s drop%[5]s
		iifname "%[1]s" ip daddr { %[6]s } drop
		iifname "%[1]s" accept
		oifname "%[1]s" ct state established,related accept
		oifname "%[1]s" drop
	}
}
table ip entnat {
	chain postrouting {
		type nat hook postrouting priority 100; policy accept;
		ip saddr %[4]s oifname != "%[1]s" masquerade
	}
}
`, BridgeName, n.Gateway, 7777, n.Subnet.String(), allowRule, strings.Join(sandboxBlockedNets, ", "), blockedPortsSet, blockedPortsElements(blockedPorts))
}

func (n Network) dockerCompat() {
	if exec.Command("iptables", "-L", "DOCKER-USER", "-n").Run() != nil {
		return
	}
	rules := [][]string{
		{"DOCKER-USER", "-i", BridgeName, "-j", "ACCEPT"},
		{"DOCKER-USER", "-o", BridgeName, "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"},
	}
	for _, r := range rules {
		check := append([]string{"-C"}, r...)
		if exec.Command("iptables", check...).Run() != nil {
			exec.Command("iptables", append([]string{"-I"}, r...)...).Run()
		}
	}
}

func tapName(id string) string {
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("bt%x", sum[:5])
}

func macAddress(id string) string {
	sum := sha256.Sum256([]byte("mac:" + id))
	return fmt.Sprintf("52:54:%02x:%02x:%02x:%02x", sum[0], sum[1], sum[2], sum[3])
}

const ipForwardPath = "/proc/sys/net/ipv4/ip_forward"

func enableForwarding() error {
	if b, err := os.ReadFile(ipForwardPath); err == nil && strings.TrimSpace(string(b)) == "1" {
		return nil
	}
	if err := os.WriteFile(ipForwardPath, []byte("1"), 0o644); err != nil {
		return fmt.Errorf("IPv4 forwarding is off and the worker may not turn it on (%v); run 'sudo ent worker install-unit' or set net.ipv4.ip_forward=1", err)
	}
	return nil
}

func tapArgs(name string, uid int) []string {
	return []string{"tuntap", "add", "dev", name, "mode", "tap", "user", fmt.Sprint(uid), "group", fmt.Sprint(uid)}
}

func createTap(name, ip, mac string, uid int) error {
	if linkExists(name) {
		exec.Command("ip", "link", "del", name).Run()
	}
	if err := run("ip", tapArgs(name, uid)...); err != nil {
		return err
	}
	if err := run("ip", "link", "set", name, "master", BridgeName); err != nil {
		return err
	}
	exec.Command("bridge", "link", "set", "dev", name, "isolated", "on").Run()
	if err := guardTap(name, ip, mac); err != nil {
		return err
	}
	return run("ip", "link", "set", name, "up")
}

func tapAddress(name, ip string) string {
	return fmt.Sprintf(`{ "%s" . %s }`, name, ip)
}

func guardTap(name, ip, mac string) error {
	if err := run("nft", "add", "element", "bridge", "ent_guard", "macs", tapAddress(name, mac)); err != nil {
		return err
	}
	return run("nft", "add", "element", "bridge", "ent_guard", "addrs", tapAddress(name, ip))
}

func deleteTap(name, ip, mac string) {
	exec.Command("nft", "delete", "element", "bridge", "ent_guard", "addrs", tapAddress(name, ip)).Run()
	exec.Command("nft", "delete", "element", "bridge", "ent_guard", "macs", tapAddress(name, mac)).Run()
	if linkExists(name) {
		exec.Command("ip", "link", "del", name).Run()
	}
}
