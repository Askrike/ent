package browsercookies

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/crypto/pbkdf2"
	_ "modernc.org/sqlite"

	"github.com/Askrike/ent/internal/api"
)

type kind int

const (
	chromium kind = iota
	firefox
	safari
)

type Source struct {
	Browser string
	Profile string
	Path    string
	Blocked bool
	kind    kind
	keyring string
	root    string
}

var ErrNeedsFullDiskAccess = errors.New("macOS needs Full Disk Access to read Safari's cookies")

var errAppBoundEncryption = errors.New("app-bound")

var openFile = func(path string) (*os.File, error) { return os.Open(path) }

func (s Source) Label() string {
	if s.Profile == "" || s.Profile == "Default" {
		return s.Browser
	}
	return s.Browser + " (" + s.Profile + ")"
}

type chromiumBrowser struct {
	name    string
	linux   string
	mac     string
	windows string
	keyring string
}

var chromiumBrowsers = []chromiumBrowser{
	{"Chrome", "google-chrome", "Google/Chrome", "Google/Chrome/User Data", "Chrome Safe Storage"},
	{"Chromium", "chromium", "Chromium", "Chromium/User Data", "Chromium Safe Storage"},
	{"Brave", "BraveSoftware/Brave-Browser", "BraveSoftware/Brave-Browser", "BraveSoftware/Brave-Browser/User Data", "Brave Safe Storage"},
	{"Edge", "microsoft-edge", "Microsoft Edge", "Microsoft/Edge/User Data", "Microsoft Edge Safe Storage"},
	{"Arc", "", "Arc/User Data", "", "Arc Safe Storage"},
	{"Chrome", "ent-chrome", "", "", "Chrome Safe Storage"},
}

func Sources() []Source {
	home, _ := os.UserHomeDir()
	var out []Source
	for _, b := range chromiumBrowsers {
		root := ""
		switch runtime.GOOS {
		case "darwin":
			if b.mac != "" {
				root = filepath.Join(home, "Library", "Application Support", b.mac)
			}
		case "windows":
			if b.windows != "" && os.Getenv("LOCALAPPDATA") != "" {
				root = filepath.Join(os.Getenv("LOCALAPPDATA"), filepath.FromSlash(b.windows))
			}
		default:
			if b.linux != "" {
				root = filepath.Join(home, ".config", b.linux)
			}
		}
		if root == "" {
			continue
		}
		profiles, _ := filepath.Glob(filepath.Join(root, "*"))
		for _, dir := range profiles {
			for _, rel := range []string{"Network/Cookies", "Cookies"} {
				path := filepath.Join(dir, rel)
				if fileExists(path) {
					out = append(out, Source{Browser: b.name, Profile: filepath.Base(dir), Path: path, kind: chromium, keyring: b.keyring, root: root})
					break
				}
			}
		}
	}
	firefoxRoot := filepath.Join(home, ".mozilla", "firefox")
	switch runtime.GOOS {
	case "darwin":
		firefoxRoot = filepath.Join(home, "Library", "Application Support", "Firefox", "Profiles")
	case "windows":
		firefoxRoot = filepath.Join(os.Getenv("APPDATA"), "Mozilla", "Firefox", "Profiles")
	}
	profiles, _ := filepath.Glob(filepath.Join(firefoxRoot, "*", "cookies.sqlite"))
	for _, path := range profiles {
		profile := filepath.Base(filepath.Dir(path))
		if _, name, ok := strings.Cut(profile, "."); ok {
			profile = name
		}
		if profile == "default-release" {
			profile = ""
		}
		out = append(out, Source{Browser: "Firefox", Profile: profile, Path: path, kind: firefox})
	}
	if path := os.Getenv("ENT_SAFARI_COOKIES"); path != "" {
		if found, blocked := probe(path); found {
			out = append(out, Source{Browser: "Safari", Path: path, Blocked: blocked, kind: safari})
		}
	} else if runtime.GOOS == "darwin" {
		out = append(out, safariSources(home)...)
	}
	rank(out)
	return out
}

func rank(sources []Source) {
	slices.SortStableFunc(sources, func(a, b Source) int {
		if a.Blocked != b.Blocked {
			if a.Blocked {
				return 1
			}
			return -1
		}
		return api.BrowserRank(a.Browser) - api.BrowserRank(b.Browser)
	})
}

func Browsers(sources []Source) []string {
	var names []string
	for _, s := range sources {
		if !slices.Contains(names, s.Browser) {
			names = append(names, s.Browser)
		}
	}
	slices.SortStableFunc(names, func(a, b string) int {
		if blockedA, blockedB := NeedsAccess(sources, a), NeedsAccess(sources, b); blockedA != blockedB {
			if blockedA {
				return 1
			}
			return -1
		}
		return api.BrowserRank(a) - api.BrowserRank(b)
	})
	return names
}

func NeedsAccess(sources []Source, browser string) bool {
	found := false
	for _, s := range sources {
		if !strings.EqualFold(s.Browser, browser) && !strings.EqualFold(s.Label(), browser) {
			continue
		}
		if !s.Blocked {
			return false
		}
		found = true
	}
	return found
}

func BlockedBrowsers(sources []Source) []string {
	var out []string
	for _, name := range Browsers(sources) {
		if NeedsAccess(sources, name) {
			out = append(out, name)
		}
	}
	return out
}

func Count(src Source, domains []string) int {
	if src.Blocked {
		return 0
	}
	switch src.kind {
	case safari:
		cookies, err := readSafari(src.Path, domains)
		if err != nil {
			return 0
		}
		return len(cookies)
	case firefox:
		return countHosts(src.Path, `SELECT host FROM moz_cookies`, domains)
	}
	return countHosts(src.Path, `SELECT host_key FROM cookies`, domains)
}

func countHosts(path, query string, domains []string) int {
	db, done, err := openSnapshot(path)
	if err != nil {
		return 0
	}
	defer done()
	rows, err := db.Query(query)
	if err != nil {
		return 0
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var host string
		if rows.Scan(&host) == nil && HostMatches(host, domains) {
			n++
		}
	}
	return n
}

func Alternatives(sources []Source, except string, domains []string) []string {
	counts := map[string]int{}
	for _, s := range sources {
		if s.Blocked || strings.EqualFold(s.Browser, except) {
			continue
		}
		counts[s.Browser] += Count(s, domains)
	}
	var out []string
	for _, name := range Browsers(sources) {
		if counts[name] > 0 {
			out = append(out, name)
		}
	}
	return out
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func HostMatches(host string, domains []string) bool {
	h := strings.TrimPrefix(strings.ToLower(host), ".")
	for _, d := range domains {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

func Read(src Source, domains []string) ([]api.BrowserCookie, error) {
	switch src.kind {
	case firefox:
		return readFirefox(src.Path, domains)
	case safari:
		if src.Blocked {
			return nil, ErrNeedsFullDiskAccess
		}
		return readSafari(src.Path, domains)
	}
	return readChromium(src, domains)
}

func BestSource(sources []Source, browser string, domains []string) (Source, []api.BrowserCookie, error) {
	var best Source
	var bestCookies []api.BrowserCookie
	var lastErr error
	for _, s := range sources {
		if browser != "" && !strings.EqualFold(s.Browser, browser) && !strings.EqualFold(s.Label(), browser) {
			continue
		}
		cookies, err := Read(s, domains)
		if err != nil {
			lastErr = err
			continue
		}
		if len(cookies) > len(bestCookies) {
			best, bestCookies = s, cookies
		}
	}
	if bestCookies == nil && lastErr != nil {
		return Source{}, nil, lastErr
	}
	return best, bestCookies, nil
}

func snapshot(path string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "ent-cookies-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	for _, suffix := range []string{"", "-wal", "-journal"} {
		raw, err := os.ReadFile(path + suffix)
		if err != nil {
			if suffix == "" {
				cleanup()
				return "", nil, err
			}
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, "cookies.db"+suffix), raw, 0o600); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	return filepath.Join(dir, "cookies.db"), cleanup, nil
}

func openSnapshot(path string) (*sql.DB, func(), error) {
	copyPath, cleanup, err := snapshot(path)
	if err != nil {
		return nil, nil, err
	}
	db, err := sql.Open("sqlite", "file:"+copyPath+"?mode=ro")
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return db, func() { db.Close(); cleanup() }, nil
}

const chromeEpochOffset = 11644473600

func readChromium(src Source, domains []string) ([]api.BrowserCookie, error) {
	db, done, err := openSnapshot(src.Path)
	if err != nil {
		return nil, explainLockedFile(err, src.Browser)
	}
	defer done()
	version := 0
	db.QueryRow(`SELECT value FROM meta WHERE key = 'version'`).Scan(&version)
	keys, err := chromiumKeys(src)
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT host_key, name, path, is_secure, is_httponly, has_expires, expires_utc, samesite, value, encrypted_value FROM cookies`)
	if err != nil {
		return nil, fmt.Errorf("read %s cookies: %w", src.Label(), err)
	}
	defer rows.Close()
	var out []api.BrowserCookie
	appBound := false
	for rows.Next() {
		var host, name, path, value string
		var secure, httpOnly, hasExpires bool
		var expires int64
		var sameSite int
		var enc []byte
		if err := rows.Scan(&host, &name, &path, &secure, &httpOnly, &hasExpires, &expires, &sameSite, &value, &enc); err != nil {
			return nil, err
		}
		if !HostMatches(host, domains) {
			continue
		}
		if value == "" && len(enc) > 0 {
			value, err = decryptChromium(enc, keys, version)
			if err != nil {
				appBound = appBound || errors.Is(err, errAppBoundEncryption)
				continue
			}
		}
		c := api.BrowserCookie{Name: name, Value: value, Domain: host, Path: path, Secure: secure, HTTPOnly: httpOnly, SameSite: chromiumSameSite(sameSite)}
		if hasExpires && expires > 0 {
			c.Expires = float64(expires)/1e6 - chromeEpochOffset
		}
		out = append(out, c)
	}
	if len(out) == 0 && appBound {
		return nil, fmt.Errorf("%s on Windows locks its cookies to %s itself, so ent cannot copy them: sign in to the site in Firefox and copy from there, or use Sign in on a remote desktop", src.Browser, src.Browser)
	}
	return out, rows.Err()
}

func chromiumSameSite(v int) string {
	switch v {
	case 1:
		return "Lax"
	case 2:
		return "Strict"
	case 0:
		return "None"
	}
	return ""
}

func chromiumKeys(src Source) ([][]byte, error) {
	if runtime.GOOS == "windows" {
		key, err := windowsChromiumKey(filepath.Join(src.root, "Local State"))
		if err != nil {
			return nil, fmt.Errorf("could not unlock %s's cookie key: %w", src.Browser, err)
		}
		return [][]byte{key}, nil
	}
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("security", "find-generic-password", "-w", "-s", src.keyring).Output()
		if err != nil {
			return nil, fmt.Errorf("could not read %q from the macOS keychain (allow it when macOS asks): %w", src.keyring, err)
		}
		return [][]byte{pbkdf2.Key([]byte(strings.TrimSpace(string(out))), []byte("saltysalt"), 1003, 16, sha1.New)}, nil
	}
	keys := [][]byte{pbkdf2.Key([]byte("peanuts"), []byte("saltysalt"), 1, 16, sha1.New)}
	if secret := linuxKeyringSecret(src); secret != "" {
		keys = append(keys, pbkdf2.Key([]byte(secret), []byte("saltysalt"), 1, 16, sha1.New))
	}
	keys = append(keys, pbkdf2.Key(nil, []byte("saltysalt"), 1, 16, sha1.New))
	return keys, nil
}

func linuxKeyringSecret(src Source) string {
	application := strings.ToLower(src.Browser)
	out, err := exec.Command("secret-tool", "lookup", "application", application).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func decryptChromium(enc []byte, keys [][]byte, version int) (string, error) {
	if len(enc) < 3 {
		return "", errors.New("short value")
	}
	prefix := string(enc[:3])
	if prefix == "v20" {
		return "", errAppBoundEncryption
	}
	if prefix != "v10" && prefix != "v11" {
		return "", errors.New("unsupported cookie encryption " + prefix)
	}
	ct := enc[3:]
	for _, key := range keys {
		out, ok := decryptWithKey(ct, key)
		if !ok {
			continue
		}
		if version >= 24 && len(out) >= 32 {
			out = out[32:]
		}
		if !printable(out) {
			continue
		}
		return string(out), nil
	}
	return "", errors.New("could not decrypt cookie")
}

const (
	windowsKeySize = 32
	gcmNonceSize   = 12
)

func decryptWithKey(ct, key []byte) ([]byte, bool) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, false
	}
	if len(key) == windowsKeySize {
		gcm, err := cipher.NewGCM(block)
		if err != nil || len(ct) < gcmNonceSize+gcm.Overhead() {
			return nil, false
		}
		out, err := gcm.Open(nil, ct[:gcmNonceSize], ct[gcmNonceSize:], nil)
		return out, err == nil
	}
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return nil, false
	}
	out := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, []byte(strings.Repeat(" ", aes.BlockSize))).CryptBlocks(out, ct)
	pad := int(out[len(out)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(out) {
		return nil, false
	}
	return out[:len(out)-pad], true
}

func printable(b []byte) bool {
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func readFirefox(path string, domains []string) ([]api.BrowserCookie, error) {
	db, done, err := openSnapshot(path)
	if err != nil {
		return nil, explainLockedFile(err, "Firefox")
	}
	defer done()
	rows, err := db.Query(`SELECT host, name, value, path, expiry, isSecure, isHttpOnly, sameSite FROM moz_cookies`)
	if err != nil {
		return nil, fmt.Errorf("read Firefox cookies: %w", err)
	}
	defer rows.Close()
	var out []api.BrowserCookie
	for rows.Next() {
		var host, name, value, cpath string
		var expiry int64
		var secure, httpOnly bool
		var sameSite int
		if err := rows.Scan(&host, &name, &value, &cpath, &expiry, &secure, &httpOnly, &sameSite); err != nil {
			return nil, err
		}
		if !HostMatches(host, domains) {
			continue
		}
		c := api.BrowserCookie{Name: name, Value: value, Domain: host, Path: cpath, Secure: secure, HTTPOnly: httpOnly, SameSite: firefoxSameSite(sameSite)}
		if expiry > 1e11 {
			expiry /= 1000
		}
		if expiry > 0 {
			c.Expires = float64(expiry)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func firefoxSameSite(v int) string {
	switch v {
	case 1:
		return "Lax"
	case 2:
		return "Strict"
	}
	return "None"
}
