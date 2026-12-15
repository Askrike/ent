package sandboxtools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/metadata"
)

type CreateLoginInput struct {
	Site           string            `json:"site"`
	Username       string            `json:"username"`
	Label          string            `json:"label,omitempty"`
	Fields         map[string]string `json:"fields,omitempty"`
	PasswordLength int               `json:"passwordLength,omitempty"`
	NoSymbols      bool              `json:"noSymbols,omitempty"`
}

type SaveLoginInput struct {
	Site     string            `json:"site"`
	Username string            `json:"username,omitempty"`
	Label    string            `json:"label,omitempty"`
	Via      string            `json:"via,omitempty"`
	Fields   map[string]string `json:"fields"`
}

func CreateLogin(ctx context.Context, in CreateLoginInput) (string, error) {
	return createLogin(ctx, metadata.RequestContext, in)
}

func SaveLogin(ctx context.Context, in SaveLoginInput) (string, error) {
	return saveLogin(ctx, metadata.RequestContext, in)
}

func createLogin(ctx context.Context, request LoginRequester, in CreateLoginInput) (string, error) {
	if strings.TrimSpace(in.Site) == "" || strings.TrimSpace(in.Username) == "" {
		return "", errors.New("site and username are required: the site you sign up on and the email or user name you sign up with")
	}
	var out api.ClaudeLoginResult
	body := api.ClaudeLoginGenerate{Site: in.Site, Username: in.Username, Label: in.Label, Fields: in.Fields, PasswordLength: in.PasswordLength, NoSymbols: in.NoSymbols}
	if err := request(ctx, http.MethodPost, "/v1/logins/generate", body, &out); err != nil {
		return "", fmt.Errorf("could not create the login: %w", err)
	}
	lead := fmt.Sprintf("Saved login %s for %s in the user's ent password manager (Settings → Password manager), marked as created by you, with a new %d-character password that ent generated", out.ID, out.Site, out.PasswordLength)
	if out.Updated {
		lead = fmt.Sprintf("Gave login %s for %s a new %d-character password that ent generated; the old one is gone", out.ID, out.Site, out.PasswordLength)
	}
	return fmt.Sprintf(`%s. Its fields are %s. You never see the password, so never write, guess or repeat it. On the sign-up form, call fill_secret with login %q, field "password" and the password input's CSS selector; for a "confirm password" input call fill_secret again with the same login and field and that input's selector. Type the username yourself or with field "username". If the site rejects the password, call create_login again with the same site and username and passwordLength or noSymbols set: that replaces the password of this login, so do it before the account exists. To sign in later, call request_login for %s: it returns this login.`, lead, describeFields(out.Fields), out.ID, out.Site), nil
}

func saveLogin(ctx context.Context, request LoginRequester, in SaveLoginInput) (string, error) {
	if strings.TrimSpace(in.Via) != "" {
		if strings.TrimSpace(in.Site) == "" || strings.TrimSpace(in.Username) == "" {
			return "", errors.New("site and username are required with via: the site and the email of the account you sign in with")
		}
	} else if strings.TrimSpace(in.Site) == "" || len(in.Fields) == 0 {
		return "", errors.New("site and fields are required, such as fields: {\"api_key\": \"...\"}")
	}
	var out api.ClaudeLoginResult
	body := api.ClaudeLoginSave{Site: in.Site, Username: in.Username, Label: in.Label, Via: in.Via, Fields: in.Fields}
	if err := request(ctx, http.MethodPost, "/v1/logins", body, &out); err != nil {
		return "", fmt.Errorf("could not save the login: %w", err)
	}
	if in.Via != "" {
		return fmt.Sprintf(`Saved login %s for %s in the user's ent password manager (Settings → Password manager): it signs in with %s as %s and has no password of its own. request_login for %s now tells you to use that sign-in button.`, out.ID, out.Site, in.Via, in.Username, out.Site), nil
	}
	verb := "Saved login " + out.ID
	if out.Updated {
		verb = "Added the values to login " + out.ID
	}
	return fmt.Sprintf(`%s for %s in the user's ent password manager (Settings → Password manager), encrypted and marked as created by you. Its fields are %s. Do not repeat the values in your replies, files or commands. Type one into Chrome later with fill_secret (login %q and the field's name), and sign in again later with request_login for %s, which returns this login.`, verb, out.Site, describeFields(out.Fields), out.ID, out.Site), nil
}
