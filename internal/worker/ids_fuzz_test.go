package worker

import (
	"path/filepath"
	"strings"
	"testing"
)

func staysDirectlyUnderVMs(t *testing.T, kind, value string) {
	t.Helper()
	if value == "" || strings.ContainsAny(value, `/\.`+"\x00\n") {
		t.Fatalf("accepted %s %q holds a separator, dot, NUL or newline", kind, value)
	}
	root := "/var/lib/bat"
	vms := filepath.Join(root, "vms")
	joined := filepath.Join(root, "vms", value)
	if filepath.Dir(joined) != vms || filepath.Base(joined) != value {
		t.Fatalf("accepted %s %q resolves to %q, outside %s", kind, value, joined, vms)
	}
}

func idSeeds(f *testing.F) {
	for _, seed := range []string{
		"", "sbabc123", "a", strings.Repeat("a", 64), strings.Repeat("a", 65),
		".", "..", "../etc", "sb/../x", "sb\\x", "sb.x", "sb\x00", "sb\n", "sbabc123\n",
		"-sb", "sb-", "sb-abc", "SBABC", "sb abc", "sbé", "/abs", "~root", "sb%2f..",
	} {
		f.Add(seed)
	}
}

func FuzzCheckSandboxID(f *testing.F) {
	idSeeds(f)
	f.Fuzz(func(t *testing.T, id string) {
		if checkSandboxID(id) == nil {
			staysDirectlyUnderVMs(t, "id", id)
		}
	})
}

func FuzzCheckSandboxName(f *testing.F) {
	idSeeds(f)
	f.Fuzz(func(t *testing.T, name string) {
		if checkSandboxName(name) == nil {
			staysDirectlyUnderVMs(t, "name", name)
			if strings.HasPrefix(name, "-") {
				t.Fatalf("accepted name %q starts with a dash and reads as a flag", name)
			}
		}
	})
}
