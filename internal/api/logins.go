package api

import "time"

const (
	LoginAsking      = "asking"
	LoginSigningIn   = "signing_in"
	LoginImporting   = "importing"
	LoginVerifying   = "verifying"
	LoginCredentials = "credentials"
	LoginSignedIn    = "signed_in"
	LoginDeclined    = "declined"
	LoginFailed      = "failed"
)

const (
	LoginMethodHere     = "here"
	LoginMethodImport   = "import"
	LoginMethodPassword = "password"
)

type SiteLoginRequest struct {
	ID           string      `json:"id"`
	SandboxID    string      `json:"sandboxId"`
	SandboxName  string      `json:"sandboxName"`
	ToolUseID    string      `json:"toolUseId,omitempty"`
	Site         string      `json:"site"`
	Reason       string      `json:"reason,omitempty"`
	URL          string      `json:"url,omitempty"`
	Domains      []string    `json:"domains"`
	State        string      `json:"state"`
	Method       string      `json:"method,omitempty"`
	Browser      string      `json:"browser,omitempty"`
	Detail       string      `json:"detail,omitempty"`
	LoginID      string      `json:"loginId,omitempty"`
	LoginHasTOTP bool        `json:"loginHasTotp,omitempty"`
	Terminals    []string    `json:"terminals"`
	Window       *ScreenRect `json:"window,omitempty"`
	CreatedAt    time.Time   `json:"createdAt"`
	UpdatedAt    time.Time   `json:"updatedAt"`
}

func (r SiteLoginRequest) Settled() bool {
	switch r.State {
	case LoginSignedIn, LoginDeclined, LoginFailed, LoginCredentials:
		return true
	}
	return false
}

type SiteLoginCreate struct {
	Site      string `json:"site"`
	Reason    string `json:"reason,omitempty"`
	URL       string `json:"url,omitempty"`
	ToolUseID string `json:"toolUseId,omitempty"`
}

type SiteLoginAnswer struct {
	Action   string `json:"action"`
	Browser  string `json:"browser,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	TOTP     string `json:"totp,omitempty"`
	Save     bool   `json:"save,omitempty"`
	LoginID  string `json:"loginId,omitempty"`
}

type ScreenRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type SiteLoginProgress struct {
	Window  *ScreenRect `json:"window,omitempty"`
	State   string      `json:"state,omitempty"`
	Detail  string      `json:"detail,omitempty"`
	Method  string      `json:"method,omitempty"`
	Browser string      `json:"browser,omitempty"`
	LoginID string      `json:"loginId,omitempty"`
}

type BrowserCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Secure   bool    `json:"secure"`
	HTTPOnly bool    `json:"httpOnly"`
	SameSite string  `json:"sameSite,omitempty"`
	Expires  float64 `json:"expires,omitempty"`
}

type CookieImport struct {
	Browser string          `json:"browser"`
	Cookies []BrowserCookie `json:"cookies"`
	Error   string          `json:"error,omitempty"`
}

type SiteLoginWait struct {
	Request SiteLoginRequest `json:"request"`
	Import  *CookieImport    `json:"import,omitempty"`
}

type SavedLogin struct {
	ID          string     `json:"id"`
	Site        string     `json:"site"`
	Username    string     `json:"username"`
	HasTOTP     bool       `json:"hasTotp"`
	Sandboxes   []string   `json:"sandboxes"`
	CreatedAt   time.Time  `json:"createdAt"`
	RefreshedAt *time.Time `json:"refreshedAt,omitempty"`
}

type SavedLoginSecret struct {
	Value   string   `json:"value"`
	Domains []string `json:"domains,omitempty"`
}

type SavedLoginCreate struct {
	Site      string   `json:"site"`
	Username  string   `json:"username"`
	Password  string   `json:"password"`
	TOTP      string   `json:"totp,omitempty"`
	Sandboxes []string `json:"sandboxes,omitempty"`
}

type SavedLoginUpdate struct {
	Username *string `json:"username,omitempty"`
	Password *string `json:"password,omitempty"`
	TOTP     *string `json:"totp,omitempty"`
}
