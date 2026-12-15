package server

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	maxClaudeLogins       = 50
	maxLoginSiteLength    = 253
	maxLoginUsername      = 320
	maxLoginLabel         = 80
	maxLoginValue         = 8 << 10
	defaultPasswordLength = 24
	minPasswordLength     = 8
	maxPasswordLength     = 128

	passwordLower   = "abcdefghijkmnopqrstuvwxyz"
	passwordUpper   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	passwordDigits  = "23456789"
	passwordSymbols = "!#%+-.=?@_"
)

func randomIndex(n int) int {
	i, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err)
	}
	return int(i.Int64())
}

func generatePassword(length int, symbols bool) string {
	classes := []string{passwordLower, passwordUpper, passwordDigits}
	if symbols {
		classes = append(classes, passwordSymbols)
	}
	all := strings.Join(classes, "")
	out := make([]byte, length)
	for i := range out {
		set := all
		if i < len(classes) {
			set = classes[i]
		}
		out[i] = set[randomIndex(len(set))]
	}
	for i := len(out) - 1; i > 0; i-- {
		j := randomIndex(i + 1)
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

func passwordLength(asked int) (int, error) {
	if asked == 0 {
		return defaultPasswordLength, nil
	}
	if asked < minPasswordLength || asked > maxPasswordLength {
		return 0, failWith(http.StatusBadRequest, fmt.Sprintf("passwordLength must be between %d and %d", minPasswordLength, maxPasswordLength))
	}
	return asked, nil
}

func claudeFieldKind(name string) string {
	switch name {
	case api.FieldTOTP:
		return api.FieldTOTP
	case api.FieldUsername, "email":
		return api.FieldText
	}
	return api.FieldSecret
}

type claudeLoginDraft struct {
	site      string
	username  string
	label     string
	fields    []api.LoginField
	values    map[string]string
	generated bool
	via       string
}

func checkLength(what, value string, limit int) error {
	if len(value) > limit || !utf8.ValidString(value) {
		return failWith(http.StatusBadRequest, fmt.Sprintf("the %s must be valid text of at most %d bytes", what, limit))
	}
	return nil
}

func newClaudeLoginDraft(site, username, label string, extra map[string]string) (claudeLoginDraft, error) {
	site, username, label = strings.TrimSpace(site), strings.TrimSpace(username), strings.TrimSpace(label)
	d := claudeLoginDraft{site: api.LoginHost(site), username: username, label: label, values: map[string]string{}}
	if site == "" || d.site == "" {
		return d, failWith(http.StatusBadRequest, "site is required, for example github.com")
	}
	for what, check := range map[string]struct {
		value string
		limit int
	}{"site": {site, maxLoginSiteLength}, "username": {username, maxLoginUsername}, "label": {label, maxLoginLabel}} {
		if err := checkLength(what, check.value, check.limit); err != nil {
			return d, err
		}
	}
	if username != "" {
		d.add(api.LoginField{Name: api.FieldUsername, Kind: api.FieldText}, username)
	}
	for _, name := range slices.Sorted(maps.Keys(extra)) {
		if err := checkLength("value of "+name, extra[name], maxLoginValue); err != nil {
			return d, err
		}
		if extra[name] == "" {
			return d, failWith(http.StatusBadRequest, "the field "+name+" is empty")
		}
		d.add(api.LoginField{Name: name}, extra[name])
	}
	return d, nil
}

func (d *claudeLoginDraft) add(f api.LoginField, value string) {
	d.fields = append(d.fields, f)
	d.values[f.Name] = value
}

func (d *claudeLoginDraft) normalize() error {
	if len(d.fields) == 0 {
		return failWith(http.StatusBadRequest, "give at least one field to save, such as api_key")
	}
	given := d.fields
	fields, err := api.NormalizeLoginFields(given)
	if err != nil {
		return failWith(http.StatusBadRequest, err.Error())
	}
	values := map[string]string{}
	for i, f := range fields {
		if given[i].Kind == "" {
			fields[i].Kind = claudeFieldKind(f.Name)
		}
		values[f.Name] = d.values[given[i].Name]
	}
	d.fields = fields
	d.values, err = cleanLoginValues(fields, values)
	return err
}

func claudeMade(l storedLogin) bool {
	return l.CreatedBy != nil
}

func (s *Server) metaOwner(r *http.Request) (store.SandboxRecord, error) {
	rec := metaSandbox(r)
	if rec.UserID == "" || rec.TemplateCopy() {
		return rec, failWith(http.StatusForbidden, "this sandbox has no owner to save logins for")
	}
	if _, err := s.store.User(r.Context(), rec.UserID); err != nil {
		return rec, failWith(http.StatusForbidden, "this sandbox has no owner to save logins for")
	}
	return rec, nil
}

func (s *Server) storeClaudeLogin(ctx context.Context, rec store.SandboxRecord, d claudeLoginDraft) (api.ClaudeLoginResult, error) {
	if err := d.normalize(); err != nil {
		return api.ClaudeLoginResult{}, err
	}
	var out api.ClaudeLoginResult
	err := s.changeLogins(ctx, rec.UserID, func(logins []storedLogin) ([]storedLogin, error) {
		creator := &api.LoginCreator{SandboxID: rec.ID, SandboxName: rec.Name, Generated: d.generated, At: time.Now().UTC()}
		i := slices.IndexFunc(logins, func(l storedLogin) bool {
			return claudeMade(l) && d.username != "" && l.Site == d.site && l.Username == d.username && slices.Contains(l.Sandboxes, rec.ID)
		})
		if i >= 0 {
			l := &logins[i]
			secrets, err := s.openLogin(*l)
			if err != nil {
				return nil, failWith(http.StatusInternalServerError, "could not unseal the login")
			}
			values := maps.Clone(secrets.values(*l))
			fields := slices.Clone(l.fields())
			for _, f := range d.fields {
				if !slices.ContainsFunc(fields, func(have api.LoginField) bool { return have.Name == f.Name }) {
					fields = append(fields, f)
				}
				values[f.Name] = d.values[f.Name]
			}
			if len(fields) > api.MaxLoginFields {
				return nil, failWith(http.StatusBadRequest, fmt.Sprintf("a login has at most %d fields", api.MaxLoginFields))
			}
			l.setValues(fields, values)
			if d.label != "" {
				l.Label = d.label
			}
			if d.via != "" {
				l.Via = d.via
			}
			creator.Generated = creator.Generated || l.CreatedBy.Generated
			l.CreatedBy = creator
			if l.Sealed, err = s.sealLogin(l.ID, loginSecrets{Values: values}); err != nil {
				return nil, err
			}
			out = api.ClaudeLoginResult{ID: l.ID, Site: l.Site, Fields: l.filledFields(), Updated: true}
			return logins, nil
		}
		if count := len(slices.DeleteFunc(slices.Clone(logins), func(l storedLogin) bool { return !claudeMade(l) })); count >= maxClaudeLogins {
			return nil, failWith(http.StatusTooManyRequests, fmt.Sprintf("Claude already saved %d logins for this account, the most it may; the user can delete old ones in Settings → Password manager", count))
		}
		l, err := s.newLogin(d.site, d.fields, d.values, []string{rec.ID})
		if err != nil {
			return nil, err
		}
		l.Label = d.label
		l.Via = d.via
		l.CreatedBy = creator
		out = api.ClaudeLoginResult{ID: l.ID, Site: l.Site, Fields: l.filledFields()}
		return append(logins, l), nil
	})
	return out, err
}

func (s *Server) handleMetaGenerateLogin(w http.ResponseWriter, r *http.Request) {
	rec, err := s.metaOwner(r)
	if err != nil {
		writeFailure(w, err)
		return
	}
	var in api.ClaudeLoginGenerate
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(in.Username) == "" {
		writeError(w, http.StatusBadRequest, "username is required: the email or user name you sign up with")
		return
	}
	length, err := passwordLength(in.PasswordLength)
	if err != nil {
		writeFailure(w, err)
		return
	}
	extra := maps.Clone(in.Fields)
	for name := range extra {
		if n := strings.ToLower(strings.TrimSpace(name)); n == api.FieldPassword || n == api.FieldUsername {
			writeError(w, http.StatusBadRequest, "pass the username as username; ent makes the password itself")
			return
		}
	}
	d, err := newClaudeLoginDraft(in.Site, in.Username, in.Label, extra)
	if err != nil {
		writeFailure(w, err)
		return
	}
	d.generated = true
	d.add(api.LoginField{Name: api.FieldPassword, Kind: api.FieldSecret}, generatePassword(length, !in.NoSymbols))
	out, err := s.storeClaudeLogin(r.Context(), rec, d)
	if err != nil {
		writeFailure(w, err)
		return
	}
	out.PasswordLength = length
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleMetaSaveLogin(w http.ResponseWriter, r *http.Request) {
	rec, err := s.metaOwner(r)
	if err != nil {
		writeFailure(w, err)
		return
	}
	var in api.ClaudeLoginSave
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	via := ""
	if in.Via != "" {
		v, err := viaHost(in.Site, in.Via)
		if err != nil {
			writeFailure(w, err)
			return
		}
		if strings.TrimSpace(in.Username) == "" || len(in.Fields) > 0 {
			writeError(w, http.StatusBadRequest, "an account that signs in with "+v+" needs only username: the email of the "+v+" account it uses")
			return
		}
		via = v
	}
	if len(in.Fields) == 0 && via == "" {
		writeError(w, http.StatusBadRequest, "give at least one value to save in fields, such as api_key")
		return
	}
	for name := range in.Fields {
		if strings.ToLower(strings.TrimSpace(name)) == api.FieldUsername {
			writeError(w, http.StatusBadRequest, "pass the username as username, not as a field")
			return
		}
	}
	d, err := newClaudeLoginDraft(in.Site, in.Username, in.Label, in.Fields)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if via != "" {
		d.via, d.fields = via, api.ViaLoginFields()
	}
	out, err := s.storeClaudeLogin(r.Context(), rec, d)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func requireBrowserSession(w http.ResponseWriter, r *http.Request) bool {
	p := principalFrom(r.Context())
	if p.sessionHash == "" || p.sandboxID != "" {
		writeError(w, http.StatusForbidden, "saved login values are only shown in the dashboard, to the signed-in user")
		return false
	}
	return true
}

func (s *Server) handleRevealLogin(w http.ResponseWriter, r *http.Request) {
	if !requireBrowserSession(w, r) {
		return
	}
	var in api.SavedLoginReveal
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	logins := s.storedLogins(r.Context(), currentUserID(r))
	i := slices.IndexFunc(logins, func(l storedLogin) bool { return l.ID == r.PathValue("lid") })
	if i < 0 {
		writeError(w, http.StatusNotFound, "saved login not found")
		return
	}
	l := logins[i]
	f, ok := l.field(in.Field)
	if !ok {
		writeError(w, http.StatusBadRequest, "this login has no field "+in.Field)
		return
	}
	secrets, err := s.openLogin(l)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not unseal the login")
		return
	}
	value, ok := secrets.values(l)[f.Name]
	if !ok {
		writeError(w, http.StatusNotFound, "this login has no "+strings.ToLower(f.Label))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, api.SavedLoginSecret{Value: value, Kind: f.Kind})
}
