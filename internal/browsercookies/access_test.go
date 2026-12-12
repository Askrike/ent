package browsercookies

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func denySafari(t *testing.T) {
	t.Helper()
	real := openFile
	openFile = func(path string) (*os.File, error) {
		if strings.Contains(path, "com.apple.Safari") {
			return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrPermission}
		}
		return real(path)
	}
	t.Cleanup(func() { openFile = real })
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("cook\x00\x00\x00\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSafariBlockedByFullDiskAccess(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, "Library", "Containers", "com.apple.Safari", "Data", "Library", "Cookies", "Cookies.binarycookies"))
	denySafari(t)
	sources := safariSources(home)
	if len(sources) != 1 || !sources[0].Blocked || sources[0].Browser != "Safari" {
		t.Fatalf("got %+v", sources)
	}
	if _, err := Read(sources[0], []string{"youtube.com"}); err != ErrNeedsFullDiskAccess {
		t.Fatalf("read error %v", err)
	}
	if _, _, err := BestSource(sources, "safari", []string{"youtube.com"}); err != ErrNeedsFullDiskAccess {
		t.Fatalf("best source error %v", err)
	}
	if !NeedsAccess(sources, "Safari") || Count(sources[0], []string{"youtube.com"}) != 0 {
		t.Fatal("blocked Safari should need access and count nothing")
	}
}

func TestSafariReadEPERMAfterProbe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "com.apple.Safari", "Cookies.binarycookies")
	writeFile(t, path)
	denySafari(t)
	if _, err := readSafari(path, []string{"example.test"}); err != ErrNeedsFullDiskAccess {
		t.Fatalf("got %v", err)
	}
}

func TestSafariProfileStoresAreFound(t *testing.T) {
	home := t.TempDir()
	library := filepath.Join(home, "Library", "Containers", "com.apple.Safari", "Data", "Library")
	writeFile(t, filepath.Join(library, "Cookies", "Cookies.binarycookies"))
	writeFile(t, filepath.Join(library, "WebKit", "WebsiteDataStore", "6A1B2C3D-0000-4000-8000-000000000001", "Cookies", "Cookies.binarycookies"))
	writeFile(t, filepath.Join(library, "WebKit", "WebsiteDataStore", "7A1B2C3D-0000-4000-8000-000000000002", "Cookies", "Cookies.binarycookies"))
	if err := os.MkdirAll(filepath.Join(library, "Safari"), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(library, "Safari", "SafariTabs.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TABLE bookmarks (id INTEGER PRIMARY KEY, subtype INT, title TEXT, external_uuid TEXT)`)
	db.Exec(`INSERT INTO bookmarks (subtype, title, external_uuid) VALUES (2, 'Work', '6a1b2c3d-0000-4000-8000-000000000001')`)
	db.Close()
	sources := safariSources(home)
	var labels []string
	for _, s := range sources {
		labels = append(labels, s.Label())
		if s.Blocked {
			t.Fatalf("%s should be readable", s.Label())
		}
	}
	if !slices.Equal(labels, []string{"Safari", "Safari (Work)", "Safari (profile 3)"}) {
		t.Fatalf("labels %v", labels)
	}
	if got := Browsers(sources); !slices.Equal(got, []string{"Safari"}) {
		t.Fatalf("browsers %v", got)
	}
}

func TestBrowsersRankByEase(t *testing.T) {
	sources := []Source{
		{Browser: "Safari", Blocked: true, kind: safari},
		{Browser: "Chrome", Profile: "Default", kind: chromium},
		{Browser: "Brave", kind: chromium},
		{Browser: "Firefox", kind: firefox},
		{Browser: "Chrome", Profile: "Profile 1", kind: chromium},
	}
	rank(sources)
	if got := Browsers(sources); !slices.Equal(got, []string{"Firefox", "Chrome", "Brave", "Safari"}) {
		t.Fatalf("ranked %v", got)
	}
	if got := BlockedBrowsers(sources); !slices.Equal(got, []string{"Safari"}) {
		t.Fatalf("blocked %v", got)
	}
	readable := []Source{{Browser: "Safari", kind: safari}, {Browser: "Chrome", kind: chromium}}
	rank(readable)
	if got := Browsers(readable); !slices.Equal(got, []string{"Chrome", "Safari"}) {
		t.Fatalf("readable Safari ranked %v", got)
	}
	blockedFirst := []Source{{Browser: "Safari", Blocked: true}, {Browser: "Safari", Profile: "Work"}}
	if NeedsAccess(blockedFirst, "Safari") {
		t.Fatal("one readable Safari profile is enough")
	}
}

func TestAlternativesHaveCookiesForTheSite(t *testing.T) {
	dir := t.TempDir()
	withSite := filepath.Join(dir, "a.sqlite")
	without := filepath.Join(dir, "b.sqlite")
	for path, host := range map[string]string{withSite: ".youtube.com", without: "example.test"} {
		db, _ := sql.Open("sqlite", path)
		db.Exec(`CREATE TABLE moz_cookies (host TEXT, name TEXT, value TEXT, path TEXT, expiry INT, isSecure INT, isHttpOnly INT, sameSite INT)`)
		db.Exec(`INSERT INTO moz_cookies VALUES (?, 'a', 'b', '/', 0, 1, 0, 0)`, host)
		db.Close()
	}
	chrome := filepath.Join(dir, "Cookies")
	db, _ := sql.Open("sqlite", chrome)
	db.Exec(`CREATE TABLE cookies (host_key TEXT, name TEXT, encrypted_value BLOB)`)
	db.Exec(`INSERT INTO cookies VALUES ('.google.com', 'SID', x'763130')`)
	db.Close()
	sources := []Source{
		{Browser: "Safari", Blocked: true, kind: safari},
		{Browser: "Firefox", Path: without, kind: firefox},
		{Browser: "Chrome", Path: chrome, kind: chromium},
		{Browser: "Brave", Path: withSite, kind: firefox},
	}
	got := Alternatives(sources, "Safari", []string{"youtube.com", "google.com"})
	if !slices.Equal(got, []string{"Chrome", "Brave"}) {
		t.Fatalf("alternatives %v", got)
	}
}

func TestTerminalApp(t *testing.T) {
	noParents := func(int) (int, string, bool) { return 0, "", false }
	cases := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, "Terminal"},
		{map[string]string{"TERM_PROGRAM": "iTerm.app"}, "iTerm"},
		{map[string]string{"TERM_PROGRAM": "ghostty"}, "Ghostty"},
		{map[string]string{"TERM_PROGRAM": "WarpTerminal"}, "Warp"},
		{map[string]string{"TERM_PROGRAM": "WezTerm"}, "WezTerm"},
		{map[string]string{"TERM_PROGRAM": "vscode"}, "Visual Studio Code"},
		{map[string]string{"TERM_PROGRAM": "vscode", "VSCODE_GIT_ASKPASS_NODE": "/Applications/Cursor.app/Contents/Frameworks/Cursor Helper (Plugin).app/Contents/MacOS/Cursor Helper (Plugin)"}, "Cursor"},
		{map[string]string{"TERM_PROGRAM": "tmux", "__CFBundleIdentifier": "com.mitchellh.ghostty"}, "Ghostty"},
		{map[string]string{"__CFBundleIdentifier": "com.todesktop.230313mzl4w4u92", "TERM_PROGRAM": "vscode"}, "Cursor"},
		{map[string]string{"TERM_PROGRAM": "tmux"}, ""},
	}
	for _, c := range cases {
		if got := terminalApp(func(k string) string { return c.env[k] }, 100, noParents); got != c.want {
			t.Errorf("%v: got %q want %q", c.env, got, c.want)
		}
	}
}

func TestTerminalAppWalksParents(t *testing.T) {
	tree := map[int]string{
		100: "50 -zsh",
		50:  "40 /usr/bin/login",
		40:  "1 /Applications/Visual Studio Code.app/Contents/Frameworks/Code Helper (Plugin).app/Contents/MacOS/Code Helper (Plugin)",
	}
	parent := func(pid int) (int, string, bool) {
		line, ok := tree[pid]
		if !ok {
			return 0, "", false
		}
		return parsePS("  " + line + "\n")
	}
	if got := terminalApp(func(string) string { return "" }, 100, parent); got != "Visual Studio Code" {
		t.Fatalf("got %q", got)
	}
	tree[40] = "1 /usr/sbin/sshd"
	if got := terminalApp(func(string) string { return "" }, 100, parent); got != "" {
		t.Fatalf("over ssh got %q", got)
	}
}
