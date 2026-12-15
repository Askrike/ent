package api

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

func LoginHost(site string) string {
	site = strings.ToLower(strings.TrimSpace(site))
	if !strings.Contains(site, "://") {
		site = "https://" + site
	}
	if u, err := url.Parse(site); err == nil && u.Hostname() != "" {
		site = u.Hostname()
	}
	return strings.TrimSuffix(strings.TrimPrefix(site, "www."), ".")
}

var microsoftAccountDomains = []string{"outlook.com", "hotmail.com", "live.com", "login.live.com", "outlook.live.com", "login.microsoftonline.com", "outlook.office.com", "office.com", "outlook.cloud.microsoft", "microsoft.com"}

var relatedLoginDomains = map[string][]string{
	"youtube.com":  {"youtube.com", "google.com", "accounts.google.com", "youtube-nocookie.com"},
	"google.com":   {"google.com", "accounts.google.com"},
	"gmail.com":    {"google.com", "accounts.google.com", "mail.google.com"},
	"github.com":   {"github.com"},
	"outlook.com":  microsoftAccountDomains,
	"hotmail.com":  microsoftAccountDomains,
	"live.com":     microsoftAccountDomains,
	"x.com":        {"x.com", "twitter.com"},
	"twitter.com":  {"x.com", "twitter.com"},
	"linkedin.com": {"linkedin.com"},
}

func LoginDomains(site string) []string {
	if d, ok := relatedLoginDomains[site]; ok {
		return slices.Clone(d)
	}
	return []string{site}
}

const MaxOtherLoginSites = 20

func NormalizeOtherLoginSites(site string, others []string) ([]string, error) {
	primary := LoginHost(site)
	out := []string{}
	for _, raw := range others {
		host := LoginHost(raw)
		if host == "" || host == primary || slices.Contains(out, host) {
			continue
		}
		if strings.ContainsAny(host, " \t/@") || !strings.Contains(host, ".") && !strings.HasPrefix(host, "localhost") {
			return nil, fmt.Errorf("%q is not a site, write it like outlook.live.com", strings.TrimSpace(raw))
		}
		out = append(out, host)
	}
	if len(out) > MaxOtherLoginSites {
		return nil, fmt.Errorf("a login can sign in on at most %d other sites", MaxOtherLoginSites)
	}
	return out, nil
}

func LoginSitesDomains(sites ...string) []string {
	var out []string
	for _, site := range sites {
		for _, d := range LoginDomains(LoginHost(site)) {
			if !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

func HostUnder(host string, domains []string) bool {
	h := strings.TrimPrefix(strings.ToLower(host), ".")
	for _, d := range domains {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

func LoginServesSite(sites []string, site string) bool {
	host := LoginHost(site)
	if HostUnder(host, LoginSitesDomains(sites...)) {
		return true
	}
	asked := LoginDomains(host)
	return slices.ContainsFunc(sites, func(s string) bool { return HostUnder(LoginHost(s), asked) })
}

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
	ID           string       `json:"id"`
	SandboxID    string       `json:"sandboxId"`
	SandboxName  string       `json:"sandboxName"`
	ToolUseID    string       `json:"toolUseId,omitempty"`
	ClaudeID     string       `json:"claudeId,omitempty"`
	Site         string       `json:"site"`
	Reason       string       `json:"reason,omitempty"`
	URL          string       `json:"url,omitempty"`
	Domains      []string     `json:"domains"`
	State        string       `json:"state"`
	Method       string       `json:"method,omitempty"`
	Browser      string       `json:"browser,omitempty"`
	Detail       string       `json:"detail,omitempty"`
	Fields       []LoginField `json:"fields"`
	LoginID      string       `json:"loginId,omitempty"`
	LoginHasTOTP bool         `json:"loginHasTotp,omitempty"`
	LoginFields  []LoginField `json:"loginFields,omitempty"`
	LoginVia     string       `json:"loginVia,omitempty"`
	LoginAccount string       `json:"loginAccount,omitempty"`
	Terminals    []string     `json:"terminals"`
	NeedsAccess  []string     `json:"needsAccess,omitempty"`
	Problem      string       `json:"problem,omitempty"`
	App          string       `json:"app,omitempty"`
	Alternatives []string     `json:"alternatives,omitempty"`
	Failure      string       `json:"failure,omitempty"`
	Window       *ScreenRect  `json:"window,omitempty"`
	CreatedAt    time.Time    `json:"createdAt"`
	UpdatedAt    time.Time    `json:"updatedAt"`
}

func (r SiteLoginRequest) Settled() bool {
	switch r.State {
	case LoginSignedIn, LoginDeclined, LoginFailed, LoginCredentials:
		return true
	}
	return false
}

type SiteLoginCreate struct {
	Site      string       `json:"site"`
	Reason    string       `json:"reason,omitempty"`
	URL       string       `json:"url,omitempty"`
	Fields    []LoginField `json:"fields,omitempty"`
	ToolUseID string       `json:"toolUseId,omitempty"`
	ClaudeID  string       `json:"claudeId,omitempty"`
}

type SiteLoginAnswer struct {
	Action   string            `json:"action"`
	Browser  string            `json:"browser,omitempty"`
	Values   map[string]string `json:"values,omitempty"`
	Username string            `json:"username,omitempty"`
	Password string            `json:"password,omitempty"`
	TOTP     string            `json:"totp,omitempty"`
	Save     bool              `json:"save,omitempty"`
	LoginID  string            `json:"loginId,omitempty"`
}

func (a SiteLoginAnswer) FieldValues() map[string]string {
	return LegacyValues(a.Values, a.Username, a.Password, a.TOTP)
}

func LegacyValues(values map[string]string, username, password, totp string) map[string]string {
	out := map[string]string{}
	for name, value := range values {
		out[name] = value
	}
	for name, value := range map[string]string{FieldUsername: username, FieldPassword: password, FieldTOTP: totp} {
		if _, set := out[name]; !set && value != "" {
			out[name] = value
		}
	}
	return out
}

const (
	FieldText   = "text"
	FieldSecret = "secret"
	FieldTOTP   = "totp"

	FieldUsername = "username"
	FieldPassword = "password"
)

type LoginField struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Optional bool   `json:"optional,omitempty"`
	Hint     string `json:"hint,omitempty"`
}

func DefaultLoginFields() []LoginField {
	return []LoginField{
		{Name: FieldUsername, Label: "Username or email", Kind: FieldText},
		{Name: FieldPassword, Label: "Password", Kind: FieldSecret},
		{Name: FieldTOTP, Label: "2FA secret", Kind: FieldTOTP, Optional: true},
	}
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
	Browser      string          `json:"browser"`
	Cookies      []BrowserCookie `json:"cookies"`
	Error        string          `json:"error,omitempty"`
	Problem      string          `json:"problem,omitempty"`
	App          string          `json:"app,omitempty"`
	Alternatives []string        `json:"alternatives,omitempty"`
}

const ProblemFullDiskAccess = "full_disk_access"

func BrowserRank(name string) int {
	base, _, _ := strings.Cut(name, " (")
	switch base {
	case "Firefox":
		return 0
	case "Chrome", "Chromium", "Brave", "Edge", "Arc":
		return 1
	case "Safari":
		return 2
	}
	return 3
}

type SiteLoginWait struct {
	Request SiteLoginRequest `json:"request"`
	Import  *CookieImport    `json:"import,omitempty"`
}

type SavedLogin struct {
	ID          string        `json:"id"`
	Site        string        `json:"site"`
	Username    string        `json:"username"`
	HasTOTP     bool          `json:"hasTotp"`
	Fields      []LoginField  `json:"fields"`
	Filled      []string      `json:"filled"`
	Sandboxes   []string      `json:"sandboxes"`
	OtherSites  []string      `json:"otherSites"`
	Domains     []string      `json:"domains"`
	Label       string        `json:"label,omitempty"`
	Via         string        `json:"via,omitempty"`
	CreatedBy   *LoginCreator `json:"createdBy,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	RefreshedAt *time.Time    `json:"refreshedAt,omitempty"`
}

type LoginCreator struct {
	SandboxID   string    `json:"sandboxId"`
	SandboxName string    `json:"sandboxName"`
	Generated   bool      `json:"generated,omitempty"`
	At          time.Time `json:"at"`
}

type ClaudeLoginGenerate struct {
	Site           string            `json:"site"`
	Username       string            `json:"username"`
	Label          string            `json:"label,omitempty"`
	Fields         map[string]string `json:"fields,omitempty"`
	PasswordLength int               `json:"passwordLength,omitempty"`
	NoSymbols      bool              `json:"noSymbols,omitempty"`
}

type ClaudeLoginSave struct {
	Site     string            `json:"site"`
	Username string            `json:"username,omitempty"`
	Label    string            `json:"label,omitempty"`
	Via      string            `json:"via,omitempty"`
	Fields   map[string]string `json:"fields"`
}

type ClaudeLoginResult struct {
	ID             string       `json:"id"`
	Site           string       `json:"site"`
	Fields         []LoginField `json:"fields"`
	Updated        bool         `json:"updated,omitempty"`
	PasswordLength int          `json:"passwordLength,omitempty"`
}

type SavedLoginReveal struct {
	Field string `json:"field"`
}

type SavedLoginSecret struct {
	Value   string   `json:"value"`
	Kind    string   `json:"kind,omitempty"`
	Domains []string `json:"domains,omitempty"`
}

type SavedLoginCreate struct {
	Site       string            `json:"site"`
	Fields     []LoginField      `json:"fields,omitempty"`
	Values     map[string]string `json:"values,omitempty"`
	Username   string            `json:"username,omitempty"`
	Password   string            `json:"password,omitempty"`
	TOTP       string            `json:"totp,omitempty"`
	Via        string            `json:"via,omitempty"`
	Sandboxes  []string          `json:"sandboxes,omitempty"`
	OtherSites []string          `json:"otherSites,omitempty"`
}

type SavedLoginUpdate struct {
	Values     map[string]string `json:"values,omitempty"`
	Username   *string           `json:"username,omitempty"`
	Password   *string           `json:"password,omitempty"`
	TOTP       *string           `json:"totp,omitempty"`
	OtherSites *[]string         `json:"otherSites,omitempty"`
}

const MaxLoginFields = 12

func NormalizeLoginFields(fields []LoginField) ([]LoginField, error) {
	if len(fields) == 0 {
		return DefaultLoginFields(), nil
	}
	if len(fields) > MaxLoginFields {
		return nil, fmt.Errorf("a login has at most %d fields", MaxLoginFields)
	}
	out := make([]LoginField, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		f.Label = strings.TrimSpace(f.Label)
		f.Hint = strings.TrimSpace(f.Hint)
		f.Name = loginFieldName(f.Name)
		if f.Name == "" {
			f.Name = loginFieldName(f.Label)
		}
		if f.Name == "" {
			return nil, errors.New("every field needs a name, such as password or pin")
		}
		if seen[f.Name] {
			return nil, fmt.Errorf("the field %s appears twice", f.Name)
		}
		seen[f.Name] = true
		if f.Label == "" {
			f.Label = fieldLabel(f.Name)
		}
		switch f.Kind {
		case FieldText, FieldSecret, FieldTOTP:
		case "":
			f.Kind = defaultFieldKind(f.Name)
		default:
			return nil, fmt.Errorf("field %s has kind %q: use text, secret or totp", f.Name, f.Kind)
		}
		out = append(out, f)
	}
	if !slices.ContainsFunc(out, func(f LoginField) bool { return !f.Optional }) {
		return nil, errors.New("at least one field must be required")
	}
	return out, nil
}

func loginFieldName(raw string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if gap && b.Len() > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
			gap = false
			continue
		}
		gap = true
	}
	name := b.String()
	if len(name) > 40 {
		name = name[:40]
	}
	return name
}

var knownFieldLabels = map[string]string{
	FieldUsername: "Username or email",
	FieldPassword: "Password",
	FieldTOTP:     "2FA secret",
	"pin":         "PIN",
	"email":       "Email",
	"api_key":     "API key",
}

func fieldLabel(name string) string {
	if label, ok := knownFieldLabels[name]; ok {
		return label
	}
	label := strings.ReplaceAll(name, "_", " ")
	return strings.ToUpper(label[:1]) + label[1:]
}

func defaultFieldKind(name string) string {
	if name == FieldTOTP {
		return FieldTOTP
	}
	for _, word := range strings.Split(name, "_") {
		switch word {
		case "password", "passphrase", "passcode", "pin", "secret", "pwd":
			return FieldSecret
		}
	}
	return FieldText
}

func DisplayField(fields []LoginField) string {
	if slices.ContainsFunc(fields, func(f LoginField) bool { return f.Name == FieldUsername }) {
		return FieldUsername
	}
	for _, f := range fields {
		if f.Kind == FieldText {
			return f.Name
		}
	}
	return ""
}

type SignInProvider struct {
	Host string `json:"host"`
	Name string `json:"name"`
}

var SignInProviders = []SignInProvider{
	{Host: "google.com", Name: "Google"},
	{Host: "github.com", Name: "GitHub"},
	{Host: "microsoft.com", Name: "Microsoft"},
	{Host: "apple.com", Name: "Apple"},
}

func SignInProviderFor(raw string) (SignInProvider, bool) {
	host := LoginHost(raw)
	if host != "" && !strings.Contains(host, ".") {
		host += ".com"
	}
	i := slices.IndexFunc(SignInProviders, func(p SignInProvider) bool { return p.Host == host })
	if i < 0 {
		return SignInProvider{}, false
	}
	return SignInProviders[i], true
}

func ViaLoginFields() []LoginField {
	return []LoginField{{Name: FieldUsername, Label: "Account", Kind: FieldText}}
}
