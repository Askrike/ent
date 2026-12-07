package server

import "testing"

func TestGitHubAppTrustsOnlyApprovedInstallations(t *testing.T) {
	app := githubApp{InstallationID: 1, OwnerID: 100, Trusted: []int64{3}}
	install := func(id, accountID int64) githubInstallation {
		inst := githubInstallation{ID: id}
		inst.Account.ID = accountID
		return inst
	}
	cases := []struct {
		name string
		inst githubInstallation
		want bool
	}{
		{"primary installation", install(1, 5), true},
		{"installation on the app owner", install(2, 100), true},
		{"installation approved from the dashboard", install(3, 7), true},
		{"installation by a stranger", install(4, 8), false},
	}
	for _, c := range cases {
		if got := app.trusts(c.inst); got != c.want {
			t.Errorf("%s: trusts = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestGitHubAppSettingsURL(t *testing.T) {
	user := githubApp{Slug: "bat-abc", Owner: "alice", OwnerType: "User"}
	if got := user.settingsURL(); got != "https://github.com/settings/apps/bat-abc" {
		t.Errorf("user app settings URL = %s", got)
	}
	org := githubApp{Slug: "bat-abc", Owner: "acme", OwnerType: "Organization"}
	if got := org.settingsURL(); got != "https://github.com/organizations/acme/settings/apps/bat-abc" {
		t.Errorf("org app settings URL = %s", got)
	}
}
