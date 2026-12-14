package worker

import (
	"strings"
	"testing"
)

func TestFirewallRulesBlockLocalNetworks(t *testing.T) {
	n, err := ParseNetwork("10.77.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	rules := n.firewallRules(nil)
	for _, want := range []string{
		`iifname "bat0" ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.0.0.0/24, 192.168.0.0/16, 198.18.0.0/15, 224.0.0.0/3 } drop`,
		`iifname "bat0" meta nfproto ipv6 drop`,
		`iifname "bt*" iifname . ether saddr != @macs drop`,
		`iifname "bt*" oifname "bt*" drop`,
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("rules lack %q", want)
		}
	}
	if strings.Contains(rules, "ip daddr { 192.168.1.20/32 } accept") {
		t.Error("allow rule present without BAT_SANDBOX_ALLOW_NETS")
	}
	allowed := n.firewallRules([]string{"192.168.1.20/32"})
	allow := strings.Index(allowed, `iifname "bat0" ip daddr { 192.168.1.20/32 } accept`)
	block := strings.Index(allowed, `ip daddr { 0.0.0.0/8`)
	if allow < 0 || allow > block {
		t.Errorf("allow rule must come before the block rule:\n%s", allowed)
	}
}

func TestSandboxAllowedNets(t *testing.T) {
	t.Setenv("BAT_SANDBOX_ALLOW_NETS", "192.168.1.20, 10.1.0.0/16")
	nets, err := sandboxAllowedNets()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(nets, ",") != "192.168.1.20/32,10.1.0.0/16" {
		t.Errorf("got %v", nets)
	}
	for _, bad := range []string{"192.168.1.0/24 } accept; iifname", "fd00::/8", "lan"} {
		t.Setenv("BAT_SANDBOX_ALLOW_NETS", bad)
		if _, err := sandboxAllowedNets(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
