package sandboxtools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSignInsAreRememberedForTheBrowserTool(t *testing.T) {
	browserStorageState = filepath.Join(t.TempDir(), "state.json")
	t.Cleanup(func() { browserStorageState = BrowserStorageState })
	os.WriteFile(browserStorageState, []byte(`{"cookies":[{"name":"old","value":"1","domain":".httpbin.org","path":"/","expires":-1,"sameSite":"Lax"},{"name":"keep","value":"2","domain":"example.test","path":"/","expires":-1,"sameSite":"Lax"}],"origins":[]}`), 0o600)
	err := rememberForBrowserTool([]map[string]any{{"name": "bat_flow", "value": "v", "domain": "httpbin.org", "path": "/", "secure": true, "expires": 1.9e9}}, []string{"httpbin.org"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(browserStorageState)
	var state storageState
	json.Unmarshal(b, &state)
	names := map[string]storageCookie{}
	for _, c := range state.Cookies {
		names[c.Name] = c
	}
	if _, ok := names["old"]; ok || len(state.Cookies) != 2 {
		t.Fatalf("stale site cookies kept: %s", b)
	}
	if c := names["bat_flow"]; c.SameSite != "Lax" || !c.Secure || c.Expires != 1.9e9 {
		t.Fatalf("cookie not converted: %+v", c)
	}
	if state.Origins == nil {
		t.Fatal("origins must be a list for Playwright")
	}
}
