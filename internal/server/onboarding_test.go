package server

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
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

func TestInstallScriptRunAgainWhileSignedInSkipsLoginAndSetup(t *testing.T) {
	s := newTestServer(t)
	script := callBody(s, "GET", "/install-cli.sh", "", "").Body.String()
	check := strings.Index(script, `status --json </dev/null 2>/dev/null | grep -qF "\"baseUrl\": \"$ENT_URL\""`)
	login := strings.Index(script, `login "$ENT_URL" </dev/tty`)
	if check < 0 || login < check {
		t.Fatalf("install script does not check the sign-in before login:\n%s", script)
	}
	ps := callBody(s, "GET", "/install-cli.ps1", "", "").Body.String()
	if !strings.Contains(ps, `$Status.Contains('"baseUrl": "' + $EntUrl + '"')`) || strings.Index(ps, "status --json") > strings.Index(ps, "& $Exe login") {
		t.Fatalf("powershell install script does not check the sign-in before login:\n%s", ps)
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

func TestInstallScriptRemembersTheServerSoLoginNeedsNoAddress(t *testing.T) {
	s := newTestServer(t)
	script := callBody(s, "GET", "/install-cli.sh", "", "").Body.String()
	start := strings.Index(script, `CONFIG="`)
	end := strings.Index(script, "if ! (: </dev/tty)")
	if start < 0 || end < start {
		t.Fatalf("install script does not save the server address:\n%s", script)
	}
	home := t.TempDir()
	saveAddress := `ENT_URL="https://ent.example.com"` + "\n" + script[start:end]
	run := func() {
		cmd := exec.Command("sh", "-eu", "-c", saveAddress)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("saving the address failed: %v\n%s", err, out)
		}
	}
	run()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("ENT_CONFIG", "")
	t.Setenv("ENT_URL", "")
	t.Setenv("ENT_TOKEN", "")
	t.Setenv("ENT_SANDBOX_TOKEN", "")
	cfg, err := client.LoadConfig()
	if err != nil || cfg.URL != "https://ent.example.com" || cfg.Token != "" {
		t.Fatalf("config after install = %+v, %v", cfg, err)
	}
	info, err := os.Stat(client.ConfigPath())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode = %v, %v", info, err)
	}
	if err := client.SaveConfig(client.Config{URL: "https://other.example.com", Token: "ent_kept"}); err != nil {
		t.Fatal(err)
	}
	run()
	if cfg, _ := client.LoadConfig(); cfg.URL != "https://other.example.com" || cfg.Token != "ent_kept" {
		t.Fatalf("installing again replaced a signed-in config: %+v", cfg)
	}
}
