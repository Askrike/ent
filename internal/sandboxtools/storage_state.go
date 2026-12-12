package sandboxtools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

const BrowserStorageState = "/home/user/.cache/bat-browser/storage-state.json"

var browserStorageState = BrowserStorageState

type storageCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"sameSite"`
}

type storageState struct {
	Cookies []storageCookie   `json:"cookies"`
	Origins []json.RawMessage `json:"origins"`
}

func storageCookieFrom(c map[string]any) storageCookie {
	text := func(key string) string {
		v, _ := c[key].(string)
		return v
	}
	flag := func(key string) bool {
		v, _ := c[key].(bool)
		return v
	}
	out := storageCookie{Name: text("name"), Value: text("value"), Domain: text("domain"), Path: text("path"), Expires: -1, HTTPOnly: flag("httpOnly"), Secure: flag("secure"), SameSite: text("sameSite")}
	if expires, ok := c["expires"].(float64); ok && expires > 0 {
		out.Expires = expires
	}
	if out.Path == "" {
		out.Path = "/"
	}
	switch out.SameSite {
	case "Strict", "Lax", "None":
	default:
		out.SameSite = "Lax"
	}
	return out
}

func rememberForBrowserTool(cookies []map[string]any, domains []string) error {
	state := storageState{Cookies: []storageCookie{}, Origins: []json.RawMessage{}}
	if b, err := os.ReadFile(browserStorageState); err == nil {
		json.Unmarshal(b, &state)
	}
	state.Cookies = slices.DeleteFunc(state.Cookies, func(c storageCookie) bool { return hostIn(c.Domain, domains) })
	for _, c := range cookies {
		state.Cookies = append(state.Cookies, storageCookieFrom(c))
	}
	if state.Origins == nil {
		state.Origins = []json.RawMessage{}
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(browserStorageState), 0o700); err != nil {
		return err
	}
	tmp := browserStorageState + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, browserStorageState)
}
