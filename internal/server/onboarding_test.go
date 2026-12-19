package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestInstallScriptSignsInWithGitHubThenRunsSetup(t *testing.T) {
	s := newTestServer(t)
	script := callBody(s, "GET", "/install-cli.sh", "", "").Body.String()
	for _, want := range []string{`ENT_URL="https://ent.example.com"`, `ent$EXE" login "$ENT_URL" </dev/tty`, `ent$EXE" setup </dev/tty`} {
		if !strings.Contains(script, want) {
			t.Fatalf("install script lacks %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "__") || strings.Contains(script, "invite") {
		t.Fatalf("install script has a leftover placeholder or invite:\n%s", script)
	}
}

func TestInstallScriptWithoutATerminalSaysANewTerminalFindsEntWhenItChangedPATH(t *testing.T) {
	s := newTestServer(t)
	script := callBody(s, "GET", "/install-cli.sh", "", "").Body.String()
	want := `if [ -n "${ENT_NEW_PATH:-}" ]; then
    echo "Open a new terminal, where ent is on your PATH, and run: ent login $ENT_URL"`
	if !strings.Contains(script, want) {
		t.Fatalf("install script lacks %q:\n%s", want, script)
	}
}

func TestInstallScriptInstallsTheWindowsBinaryFromGitBash(t *testing.T) {
	s := newTestServer(t)
	script := callBody(s, "GET", "/install-cli.sh", "", "").Body.String()
	for _, want := range []string{`MINGW*|MSYS*|CYGWIN*) OS=windows; EXE=.exe`, `/download/ent-$OS-$ARCH$EXE`, `RUN=winpty`, `$RUN "$DIR/ent$EXE" setup </dev/tty`, `mv -f "$DIR/ent$EXE" "$OLD"`, `mv -f "$TMP" "$DIR/ent$EXE"`} {
		if !strings.Contains(script, want) {
			t.Fatalf("install script lacks %q:\n%s", want, script)
		}
	}
}

func TestPowerShellInstallScriptSignsInThenRunsSetup(t *testing.T) {
	s := newTestServer(t)
	script := callBody(s, "GET", "/install-cli.ps1", "", "").Body.String()
	for _, want := range []string{`$EntUrl = 'https://ent.example.com'`, `/download/ent-windows-$Arch.exe`, `& $Exe login $EntUrl`, `& $Exe setup`} {
		if !strings.Contains(script, want) {
			t.Fatalf("powershell install script lacks %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "__") {
		t.Fatalf("powershell install script has a leftover placeholder:\n%s", script)
	}
}

func TestConnectGitHubSendsStrangersToSignIn(t *testing.T) {
	s := newTestServer(t)
	rec := callBody(s, "GET", "/auth/github/connect", "", "")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/auth/github?next=/auth/github/connect" {
		t.Fatalf("connect without a session: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestClaudeShortLinkRedirectsToTheAuthorizePage(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	start := decode[api.ClaudeLoginStart](t, callBody(s, "POST", "/api/v1/integrations/claude/login", userToken(t, s, alice), ""))
	if start.ShortURL != "https://ent.example.com/auth/claude/"+start.State {
		t.Fatalf("short url %q", start.ShortURL)
	}
	rec := callBody(s, "GET", "/auth/claude/"+start.State, "", "")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != start.URL {
		t.Fatalf("redirect %d to %q, want %q", rec.Code, rec.Header().Get("Location"), start.URL)
	}
	if rec := callBody(s, "GET", "/auth/claude/nope", "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("an unknown state redirected: %d", rec.Code)
	}
}
