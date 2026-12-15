package server

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWorkerInstallScriptRefusesPlainHTTPBeforeDownloading(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	for _, url := range []string{"http://10.0.0.5:8080", "http://ent.example.com", "ftp://ent.example.com"} {
		script := strings.ReplaceAll(installWorkerScript, "__ENT_URL__", url)
		cmd := exec.Command(sh, "-s")
		cmd.Stdin = strings.NewReader(script)
		cmd.Env = []string{"PATH=/nonexistent"}
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("%s: the install script went on", url)
		}
		if !strings.Contains(string(out), url) || strings.Contains(string(out), "Installing") {
			t.Fatalf("%s: unexpected output %s", url, out)
		}
	}
}

func TestWorkerInstallScriptKeepsTheTokenOffCommandLines(t *testing.T) {
	if strings.Contains(installWorkerScript, `--token "$TOKEN"`) {
		t.Fatal("the install script passes the join token as an argument")
	}
	if !strings.Contains(installWorkerScript, `TOKEN="${ENT_JOIN_TOKEN:-}"`) || !strings.Contains(installWorkerScript, `ENT_JOIN_TOKEN="$TOKEN" /usr/local/bin/ent worker join`) {
		t.Fatal("the install script does not take the join token from ENT_JOIN_TOKEN")
	}
}
