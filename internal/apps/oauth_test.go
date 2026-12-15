package apps

import (
	"slices"
	"testing"
)

func TestSelectScopesPrecedence(t *testing.T) {
	full := Discovery{ChallengeScopes: []string{"mcp", "operator"}, ResourceScopes: []string{"read", "write"}, ServerScopes: []string{"openid", "email"}}
	cases := []struct {
		name    string
		def     Def
		d       Discovery
		granted []string
		want    []string
	}{
		{"catalogue scopes win", Def{Auth: Auth{Scopes: []string{"files"}}}, full, nil, []string{"files"}},
		{"challenge before resource metadata", Def{}, full, nil, []string{"mcp", "operator"}},
		{"resource metadata", Def{}, Discovery{ResourceScopes: []string{"read", "write"}, ServerScopes: []string{"read", "write", "admin"}}, nil, []string{"read", "write"}},
		{"nothing advertised", Def{}, Discovery{ServerScopes: []string{"openid", "profile"}}, nil, nil},
		{"offline access from the auth server", Def{}, Discovery{ResourceScopes: []string{"mcp"}, ServerScopes: []string{"email", "offline_access", "openid"}}, nil, []string{"mcp", "offline_access"}},
		{"offline access not doubled", Def{}, Discovery{ResourceScopes: []string{"mcp.read", "offline_access"}, ServerScopes: []string{"offline_access"}}, nil, []string{"mcp.read", "offline_access"}},
		{"granted scopes kept", Def{}, Discovery{ResourceScopes: []string{"mcp"}}, []string{"mcp", "mcp.write"}, []string{"mcp", "mcp.write"}},
	}
	for _, c := range cases {
		if got := SelectScopes(c.def, c.d, c.granted); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestParseScopeChallenge(t *testing.T) {
	ch := ParseScopeChallenge([]string{`Bearer error="insufficient_scope", scope="files:read files:write", resource_metadata="https://x/.well-known/oauth-protected-resource"`})
	if ch.Error != "insufficient_scope" || !slices.Equal(ch.Scopes, []string{"files:read", "files:write"}) {
		t.Fatalf("got %+v", ch)
	}
}

func TestCatalogueEntries(t *testing.T) {
	sandbox, ok := Match(Builtin, "paypal-sandbox")
	if !ok || sandbox.MCPURL != "https://mcp.sandbox.paypal.com/mcp" || sandbox.Category != "Payments" || sandbox.Auth.Kind != AuthOAuth {
		t.Fatalf("paypal sandbox: %+v", sandbox)
	}
	if live, _ := Match(Builtin, "paypal"); live.ID != "paypal" {
		t.Fatalf("paypal resolves to %s", live.ID)
	}
	figma, _ := Match(Builtin, "figma")
	if !slices.Contains(NeedsClient, "figma") || figma.Auth.SetupURL == "" {
		t.Fatalf("figma needs an admin client and a setup link: %+v", figma)
	}
	for _, name := range []string{"ent.garden", "ent", "https://ent.garden", "ent-garden"} {
		garden, ok := Match(Builtin, name)
		if !ok || garden.ID != "ent-garden" || garden.MCPURL != "https://ent.garden/x/agents/mcp" || garden.Auth.Kind != AuthKey || garden.Auth.Header != "Authorization" || garden.Auth.Prefix != "Bearer " {
			t.Fatalf("%s: %+v", name, garden)
		}
	}
}
