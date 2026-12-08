package worker

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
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

func (n Network) Setup() error {
	if err := os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644); err != nil {
		return fmt.Errorf("enable ip forwarding: %w", err)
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
	if err := n.firewall(); err != nil {
		return err
	}
	n.dockerCompat()
	return nil
}

func (n Network) firewall() error {
	exec.Command("nft", "delete", "table", "inet", "bat").Run()
	exec.Command("nft", "delete", "table", "ip", "batnat").Run()
	exec.Command("nft", "delete", "table", "bridge", "bat_guard").Run()
	rules := fmt.Sprintf(`table bridge bat_guard {
	set addrs {
		type ifname . ipv4_addr
	}
	chain prerouting {
		type filter hook prerouting priority -300; policy accept;
		iifname "bt*" ether type != { ip, arp, ip6 } drop
		iifname "bt*" ether type ip iifname . ip saddr != @addrs drop
		iifname "bt*" ether type arp iifname . arp saddr ip != @addrs drop
	}
}
table inet bat {
	chain input {
		type filter hook input priority -10; policy accept;
		iifname "%[1]s" ct state established,related accept
		iifname "%[1]s" ip daddr %[2]s tcp dport %[3]d accept
		iifname "%[1]s" ip protocol icmp accept
		iifname "%[1]s" drop
	}
	chain forward {
		type filter hook forward priority -10; policy accept;
		iifname "%[1]s" ip daddr 169.254.0.0/16 drop
		iifname "%[1]s" oifname "%[1]s" drop
		iifname "%[1]s" accept
		oifname "%[1]s" ct state established,related accept
		oifname "%[1]s" drop
	}
}
table ip batnat {
	chain postrouting {
		type nat hook postrouting priority 100; policy accept;
		ip saddr %[4]s oifname != "%[1]s" masquerade
	}
}
`, BridgeName, n.Gateway, 7777, n.Subnet.String())
	return runInput(rules, "nft", "-f", "-")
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

func createTap(name, ip string) error {
	if linkExists(name) {
		exec.Command("ip", "link", "del", name).Run()
	}
	if err := run("ip", "tuntap", "add", "dev", name, "mode", "tap"); err != nil {
		return err
	}
	if err := run("ip", "link", "set", name, "master", BridgeName); err != nil {
		return err
	}
	exec.Command("bridge", "link", "set", "dev", name, "isolated", "on").Run()
	if err := guardTap(name, ip); err != nil {
		return err
	}
	return run("ip", "link", "set", name, "up")
}

func tapAddress(name, ip string) string {
	return fmt.Sprintf(`{ "%s" . %s }`, name, ip)
}

func guardTap(name, ip string) error {
	return run("nft", "add", "element", "bridge", "bat_guard", "addrs", tapAddress(name, ip))
}

func deleteTap(name, ip string) {
	exec.Command("nft", "delete", "element", "bridge", "bat_guard", "addrs", tapAddress(name, ip)).Run()
	if linkExists(name) {
		exec.Command("ip", "link", "del", name).Run()
	}
}
