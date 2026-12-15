package sandboxtools

import (
	"context"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestCreateLoginAsksEntForThePasswordAndExplainsFillSecret(t *testing.T) {
	var sent api.ClaudeLoginGenerate
	request := func(ctx context.Context, method, path string, body, out any) error {
		if method != "POST" || path != "/v1/logins/generate" {
			t.Fatalf("%s %s", method, path)
		}
		sent = body.(api.ClaudeLoginGenerate)
		*(out.(*api.ClaudeLoginResult)) = api.ClaudeLoginResult{ID: "lg_new", Site: "shop.test", PasswordLength: 24, Fields: []api.LoginField{{Name: "username", Label: "Username or email", Kind: api.FieldText}, {Name: "password", Label: "Password", Kind: api.FieldSecret}}}
		return nil
	}
	text, err := createLogin(t.Context(), request, CreateLoginInput{Site: "shop.test", Username: "claude@shop.test", NoSymbols: true})
	if err != nil {
		t.Fatal(err)
	}
	if sent.Username != "claude@shop.test" || !sent.NoSymbols {
		t.Fatalf("sent %+v", sent)
	}
	for _, want := range []string{"lg_new", "fill_secret", `field "password"`, "Settings → Password manager", "24-character"} {
		if !strings.Contains(text, want) {
			t.Fatalf("result lacks %q: %s", want, text)
		}
	}
	if _, err := createLogin(t.Context(), request, CreateLoginInput{Site: "shop.test"}); err == nil {
		t.Fatal("created a login without a username")
	}
}

func TestSaveLoginSendsTheValuesAndNeverEchoesThem(t *testing.T) {
	request := func(ctx context.Context, method, path string, body, out any) error {
		if path != "/v1/logins" || body.(api.ClaudeLoginSave).Fields["api_key"] != "sk-live-1" {
			t.Fatalf("%s %s %+v", method, path, body)
		}
		*(out.(*api.ClaudeLoginResult)) = api.ClaudeLoginResult{ID: "lg_key", Site: "api.test", Fields: []api.LoginField{{Name: "api_key", Label: "API key", Kind: api.FieldSecret}}}
		return nil
	}
	text, err := saveLogin(t.Context(), request, SaveLoginInput{Site: "api.test", Fields: map[string]string{"api_key": "sk-live-1"}})
	if err != nil || strings.Contains(text, "sk-live-1") || !strings.Contains(text, "lg_key") {
		t.Fatalf("%v: %s", err, text)
	}
	if _, err := saveLogin(t.Context(), request, SaveLoginInput{Site: "api.test"}); err == nil {
		t.Fatal("saved a login without values")
	}
}
