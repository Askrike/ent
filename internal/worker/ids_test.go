package worker

import "testing"

func TestCheckSandboxID(t *testing.T) {
	for _, id := range []string{"sbabc23", "sb2k9mxq4zpt"} {
		if checkSandboxID(id) != nil {
			t.Errorf("%q rejected", id)
		}
	}
	for _, id := range []string{"", "..", "../../..", "../../../../etc/cron.d", "sb/x", "SB1", "sb 1", "sb.1"} {
		if checkSandboxID(id) == nil {
			t.Errorf("%q accepted", id)
		}
	}
}

func TestCheckSandboxName(t *testing.T) {
	for _, name := range []string{"mossy-oak", "a", "claude-home"} {
		if checkSandboxName(name) != nil {
			t.Errorf("%q rejected", name)
		}
	}
	for _, name := range []string{"", "-x", "a b", "x\nruncmd: [reboot]", "x root=/dev/sda", "A"} {
		if checkSandboxName(name) == nil {
			t.Errorf("%q accepted", name)
		}
	}
}
