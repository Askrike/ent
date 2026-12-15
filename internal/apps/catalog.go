package apps

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const (
	AuthOAuth = "oauth"
	AuthKey   = "key"
	AuthNone  = "none"
)

type Def struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Category    string   `json:"category,omitempty"`
	Domain      string   `json:"domain,omitempty"`
	MCPURL      string   `json:"mcpUrl"`
	Auth        Auth     `json:"auth"`
	Aliases     []string `json:"aliases,omitempty"`
	Source      string   `json:"source,omitempty"`
	Native      string   `json:"-"`
}

type Auth struct {
	Kind         string            `json:"kind"`
	Scopes       []string          `json:"scopes,omitempty"`
	ClientID     string            `json:"clientId,omitempty"`
	ClientSecret string            `json:"clientSecret,omitempty"`
	SetupURL     string            `json:"setupUrl,omitempty"`
	SetupHint    string            `json:"setupHint,omitempty"`
	Header       string            `json:"header,omitempty"`
	Prefix       string            `json:"prefix,omitempty"`
	KeyURL       string            `json:"keyUrl,omitempty"`
	Shared       bool              `json:"shared,omitempty"`
	Key          string            `json:"key,omitempty"`
	AuthURL      string            `json:"-"`
	TokenURL     string            `json:"-"`
	Params       map[string]string `json:"-"`
}

var idPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

func (d *Def) Validate() error {
	d.ID = strings.ToLower(strings.TrimSpace(d.ID))
	d.Name = strings.TrimSpace(d.Name)
	if d.ID == "" && d.Name != "" {
		d.ID = Slug(d.Name)
	}
	if !idPattern.MatchString(d.ID) {
		return fmt.Errorf("app id %q must be 2-31 lowercase letters, digits or dashes, starting with a letter", d.ID)
	}
	if d.Name == "" {
		return errors.New("an app needs a name")
	}
	u, err := url.Parse(strings.TrimSpace(d.MCPURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname()))) {
		return fmt.Errorf("the MCP URL of %s must be an https:// address", d.Name)
	}
	d.MCPURL = u.String()
	if d.Domain == "" {
		d.Domain = strings.TrimPrefix(strings.TrimPrefix(u.Hostname(), "mcp."), "api.")
	}
	switch d.Auth.Kind {
	case "":
		d.Auth.Kind = AuthOAuth
	case AuthOAuth, AuthKey, AuthNone:
	default:
		return fmt.Errorf("auth kind of %s must be oauth, key or none", d.Name)
	}
	if d.Auth.Kind == AuthKey && d.Auth.Header == "" {
		d.Auth.Header = "Authorization"
	}
	if d.Auth.Kind == AuthKey && d.Auth.Prefix == "" && strings.EqualFold(d.Auth.Header, "Authorization") {
		d.Auth.Prefix = "Bearer "
	}
	return nil
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 31 {
		s = strings.Trim(s[:31], "-")
	}
	if s != "" && (s[0] < 'a' || s[0] > 'z') {
		s = "app-" + s
	}
	return s
}

var Builtin = []Def{
	{ID: "linear", Name: "Linear", Category: "Engineering", Domain: "linear.app", MCPURL: "https://mcp.linear.app/mcp", Description: "Issues, projects, cycles and comments."},
	{ID: "notion", Name: "Notion", Category: "Docs", Domain: "notion.so", MCPURL: "https://mcp.notion.com/mcp", Description: "Search, read and write pages and databases."},
	{ID: "sentry", Name: "Sentry", Category: "Engineering", Domain: "sentry.io", MCPURL: "https://mcp.sentry.dev/mcp", Description: "Errors, issues, traces and releases."},
	{ID: "atlassian", Name: "Atlassian", Category: "Engineering", Domain: "atlassian.com", MCPURL: "https://mcp.atlassian.com/v2/mcp", Description: "Jira issues and Confluence pages.", Aliases: []string{"jira", "confluence"}},
	{ID: "figma", Name: "Figma", Category: "Design", Domain: "figma.com", MCPURL: "https://mcp.figma.com/mcp", Description: "Designs, frames, components and variables.", Auth: Auth{Kind: AuthOAuth, SetupURL: "https://www.figma.com/developers/apps"}},
	{ID: "canva", Name: "Canva", Category: "Design", Domain: "canva.com", MCPURL: "https://mcp.canva.com/mcp", Description: "Designs, brand kits and exports."},
	{ID: "vercel", Name: "Vercel", Category: "Engineering", Domain: "vercel.com", MCPURL: "https://mcp.vercel.com", Description: "Projects, deployments and logs."},
	{ID: "supabase", Name: "Supabase", Category: "Engineering", Domain: "supabase.com", MCPURL: "https://mcp.supabase.com/mcp", Description: "Projects, databases, SQL and edge functions."},
	{ID: "neon", Name: "Neon", Category: "Engineering", Domain: "neon.tech", MCPURL: "https://mcp.neon.tech/mcp", Description: "Postgres projects, branches and queries."},
	{ID: "cloudflare", Name: "Cloudflare", Category: "Engineering", Domain: "cloudflare.com", MCPURL: "https://mcp.cloudflare.com/mcp", Description: "Workers, DNS, R2 and the Cloudflare API."},
	{ID: "posthog", Name: "PostHog", Category: "Analytics", Domain: "posthog.com", MCPURL: "https://mcp.posthog.com/mcp", Description: "Product analytics, feature flags and errors."},
	{ID: "clickup", Name: "ClickUp", Category: "Projects", Domain: "clickup.com", MCPURL: "https://mcp.clickup.com/mcp", Description: "Tasks, lists, docs and comments."},
	{ID: "intercom", Name: "Intercom", Category: "Support", Domain: "intercom.com", MCPURL: "https://mcp.intercom.com/mcp", Description: "Conversations, contacts and help articles."},
	{ID: "granola", Name: "Granola", Category: "Meetings", Domain: "granola.ai", MCPURL: "https://mcp.granola.ai/mcp", Description: "Meeting notes and transcripts."},
	{ID: "webflow", Name: "Webflow", Category: "Web", Domain: "webflow.com", MCPURL: "https://mcp.webflow.com/mcp", Description: "Sites, pages and CMS collections."},
	{ID: "zapier", Name: "Zapier", Category: "Automation", Domain: "zapier.com", MCPURL: "https://mcp.zapier.com/api/v1/connect", Description: "Actions in thousands of apps through Zapier."},
	{ID: "paypal", Name: "PayPal", Category: "Payments", Domain: "paypal.com", MCPURL: "https://mcp.paypal.com/mcp", Description: "Invoices, orders and transactions."},
	{ID: "paypal-sandbox", Name: "PayPal (Sandbox)", Category: "Payments", Domain: "sandbox.paypal.com", MCPURL: "https://mcp.sandbox.paypal.com/mcp", Description: "Test invoices, orders and transactions against PayPal's sandbox."},
	{ID: "close", Name: "Close", Category: "Sales", Domain: "close.com", MCPURL: "https://mcp.close.com/mcp", Description: "Leads, contacts and opportunities."},
	{ID: "solvapay", Name: "SolvaPay", Category: "Payments", Domain: "solvapay.com", MCPURL: "https://mcp.solvapay.com/mcp", Description: "Your SolvaPay account as a seller: products, plans, customers and payments.", Auth: Auth{Kind: AuthKey, KeyURL: "https://app.solvapay.com", SetupHint: "In the SolvaPay Console open Developers → API Keys and copy a secret key: sk_sandbox_… for test payments or sk_live_… for real ones."}},
	{ID: "stripe", Name: "Stripe", Category: "Payments", Domain: "stripe.com", MCPURL: "https://mcp.stripe.com", Description: "Customers, payments, subscriptions and docs."},
	{ID: "hubspot", Name: "HubSpot", Category: "Sales", Domain: "hubspot.com", MCPURL: "https://mcp.hubspot.com/", Description: "CRM contacts, companies and deals.", Auth: Auth{Kind: AuthOAuth, SetupURL: "https://developers.hubspot.com/docs/apps/developer-platform/build-apps/integrate-with-the-remote-hubspot-mcp-server"}},
	{ID: "asana", Name: "Asana", Category: "Projects", Domain: "asana.com", MCPURL: "https://mcp.asana.com/v2/mcp", Description: "Tasks, projects and goals.", Auth: Auth{Kind: AuthOAuth, SetupURL: "https://app.asana.com/0/my-apps"}},
	{ID: "box", Name: "Box", Category: "Docs", Domain: "box.com", MCPURL: "https://mcp.box.com", Description: "Files, folders and Box AI.", Auth: Auth{Kind: AuthOAuth, SetupURL: "https://app.box.com/developers/console"}},
}

const (
	NativeGmail   = "gmail"
	NativeOutlook = "outlook"
)

var mailAliases = []string{"email", "e-mail", "mail", "inbox"}

var mailApps = []Def{
	{
		ID: "gmail", Name: "Gmail", Category: "Email", Domain: "gmail.com", MCPURL: "https://gmail.googleapis.com/gmail/v1", Native: NativeGmail,
		Description: "Search, read, draft and send email; labels, read and archive.",
		Aliases:     append([]string{"google mail", "googlemail", "googlemail.com", "google workspace mail"}, mailAliases...),
		Auth: Auth{
			Kind:      AuthOAuth,
			Scopes:    []string{"https://www.googleapis.com/auth/gmail.modify"},
			SetupURL:  "https://console.cloud.google.com/auth/clients",
			SetupHint: "In a Google Cloud project: enable the Gmail API; under Google Auth Platform fill in Branding, set Audience to Internal (only your Google Workspace organization) or External (then add each person as a test user, or publish the app), and add the scope https://www.googleapis.com/auth/gmail.modify under Data access; then create a client of type Web application with the redirect URL above, and enter its client ID and secret here.",
			AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:  "https://oauth2.googleapis.com/token",
			Params:    map[string]string{"access_type": "offline", "prompt": "consent"},
		},
	},
	{
		ID: "outlook", Name: "Outlook", Category: "Email", Domain: "outlook.com", MCPURL: "https://graph.microsoft.com/v1.0", Native: NativeOutlook,
		Description: "Search, read, draft and send email in Outlook and Microsoft 365; folders, read and archive.",
		Aliases:     append([]string{"hotmail", "hotmail.com", "live.com", "outlook mail", "microsoft outlook", "microsoft mail", "microsoft 365", "microsoft 365 mail", "office 365", "office 365 mail", "m365", "exchange", "exchange online"}, mailAliases...),
		Auth: Auth{
			Kind:      AuthOAuth,
			Scopes:    []string{"offline_access", "User.Read", "Mail.ReadWrite", "Mail.Send"},
			SetupURL:  "https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade",
			SetupHint: "In the Microsoft Entra admin center, under App registrations, choose New registration: supported account types \"Any Entra ID tenant and personal Microsoft accounts\", and the redirect URL above on the Web platform. Under API permissions add the Microsoft Graph delegated permissions offline_access, User.Read, Mail.ReadWrite and Mail.Send. Under Certificates & secrets create a client secret, then enter the Application (client) ID and the secret's value here.",
			AuthURL:   "https://login.microsoftonline.com/common/oauth2/v2.0/authorize",
			TokenURL:  "https://login.microsoftonline.com/common/oauth2/v2.0/token",
			Params:    map[string]string{"prompt": "select_account"},
		},
	},
}

var NeedsClient = []string{"hubspot", "asana", "box", "figma", "gmail", "outlook"}

func init() {
	Builtin = append(Builtin, mailApps...)
	for i := range Builtin {
		Builtin[i].Source = "builtin"
		if err := Builtin[i].Validate(); err != nil {
			panic(err)
		}
	}
}

func LoadDir(dir string) ([]Def, []error) {
	if dir == "" {
		return nil, nil
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(paths)
	var out []Def
	var errs []error
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var defs []Def
		if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
			err = json.Unmarshal(raw, &defs)
		} else {
			var d Def
			err = json.Unmarshal(raw, &d)
			defs = []Def{d}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", filepath.Base(p), err))
			continue
		}
		for _, d := range defs {
			d.Source = "file"
			d.Auth.ClientID = expandEnv(d.Auth.ClientID)
			d.Auth.ClientSecret = expandEnv(d.Auth.ClientSecret)
			d.Auth.Key = expandEnv(d.Auth.Key)
			if err := d.Validate(); err != nil {
				errs = append(errs, fmt.Errorf("%s: %v", filepath.Base(p), err))
				continue
			}
			out = append(out, d)
		}
	}
	return out, errs
}

func expandEnv(v string) string {
	if strings.HasPrefix(v, "$") {
		return os.Getenv(strings.TrimPrefix(strings.Trim(v, "${}"), "$"))
	}
	return v
}

func normalizeQuery(query string) string {
	q := strings.ToLower(strings.TrimSpace(query))
	q = strings.TrimPrefix(strings.TrimPrefix(q, "https://"), "http://")
	q = strings.TrimPrefix(q, "www.")
	return strings.TrimSuffix(q, "/")
}

func exactMatch(d Def, q string) bool {
	return d.ID == q || strings.ToLower(d.Name) == q || d.Domain == q || slices.Contains(d.Aliases, q)
}

func MatchAll(defs []Def, query string) []Def {
	q := normalizeQuery(query)
	var out []Def
	for _, d := range defs {
		if q != "" && exactMatch(d, q) {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		if d, ok := Match(defs, query); ok {
			out = append(out, d)
		}
	}
	return out
}

func Match(defs []Def, query string) (Def, bool) {
	q := normalizeQuery(query)
	if q == "" {
		return Def{}, false
	}
	for _, d := range defs {
		if exactMatch(d, q) {
			return d, true
		}
	}
	for _, d := range defs {
		if strings.HasPrefix(q, d.ID+".") || strings.HasSuffix(d.Domain, "."+q) || Slug(q) == d.ID {
			return d, true
		}
	}
	return Def{}, false
}
