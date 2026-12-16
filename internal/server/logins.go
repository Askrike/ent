package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	loginsSetting = "logins"
	totpStep      = 30
)

type storedLogin struct {
	ID          string            `json:"id"`
	Site        string            `json:"site"`
	Username    string            `json:"username"`
	Sealed      []byte            `json:"sealed"`
	HasTOTP     bool              `json:"hasTotp"`
	Fields      []api.LoginField  `json:"fields,omitempty"`
	Filled      []string          `json:"filled,omitempty"`
	Sandboxes   []string          `json:"sandboxes"`
	OtherSites  []string          `json:"otherSites,omitempty"`
	Label       string            `json:"label,omitempty"`
	Via         string            `json:"via,omitempty"`
	CreatedBy   *api.LoginCreator `json:"createdBy,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
	RefreshedAt *time.Time        `json:"refreshedAt,omitempty"`
}

type loginSecrets struct {
	Password string            `json:"password,omitempty"`
	TOTP     string            `json:"totp,omitempty"`
	Values   map[string]string `json:"values,omitempty"`
}

func (l storedLogin) fields() []api.LoginField {
	if len(l.Fields) > 0 {
		return l.Fields
	}
	return api.DefaultLoginFields()
}

func (l storedLogin) filled() []string {
	if len(l.Fields) > 0 {
		return l.Filled
	}
	filled := []string{api.FieldUsername, api.FieldPassword}
	if l.HasTOTP {
		filled = append(filled, api.FieldTOTP)
	}
	return filled
}

func (l storedLogin) field(name string) (api.LoginField, bool) {
	fields := l.fields()
	i := slices.IndexFunc(fields, func(f api.LoginField) bool { return f.Name == name })
	if i < 0 {
		return api.LoginField{}, false
	}
	return fields[i], true
}

func (l storedLogin) filledFields() []api.LoginField {
	filled := l.filled()
	return slices.DeleteFunc(slices.Clone(l.fields()), func(f api.LoginField) bool { return !slices.Contains(filled, f.Name) })
}

func (secrets loginSecrets) values(l storedLogin) map[string]string {
	if secrets.Values != nil {
		return secrets.Values
	}
	return api.LegacyValues(nil, l.Username, secrets.Password, secrets.TOTP)
}

func (l *storedLogin) setValues(fields []api.LoginField, values map[string]string) {
	l.Fields = fields
	l.Filled = []string{}
	l.HasTOTP = false
	for _, f := range fields {
		if values[f.Name] == "" {
			continue
		}
		l.Filled = append(l.Filled, f.Name)
		l.HasTOTP = l.HasTOTP || f.Kind == api.FieldTOTP
	}
	l.Username = values[api.DisplayField(fields)]
}

func (s *Server) sealLogin(id string, secrets loginSecrets) ([]byte, error) {
	plain, err := json.Marshal(secrets)
	if err != nil {
		return nil, err
	}
	return s.store.Secrets().Seal(plain, []byte(id)), nil
}

func (s *Server) openLogin(l storedLogin) (loginSecrets, error) {
	plain, _, err := s.store.Secrets().Open(l.Sealed, []byte(l.ID))
	if err != nil {
		return loginSecrets{}, err
	}
	var out loginSecrets
	err = json.Unmarshal(plain, &out)
	return out, err
}

func (s *Server) sealedWithRetiredKey(l storedLogin) bool {
	_, current, err := s.store.Secrets().Open(l.Sealed, []byte(l.ID))
	return err == nil && !current
}

func (s *Server) resealLogins(ctx context.Context) error {
	if !s.store.Secrets().HasRetiredKeys() {
		return nil
	}
	users, err := s.store.Users(ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		if !slices.ContainsFunc(s.storedLogins(ctx, u.ID), s.sealedWithRetiredKey) {
			continue
		}
		err := s.changeLogins(ctx, u.ID, func(logins []storedLogin) ([]storedLogin, error) {
			for i, l := range logins {
				if plain, current, err := s.store.Secrets().Open(l.Sealed, []byte(l.ID)); err == nil && !current {
					logins[i].Sealed = s.store.Secrets().Seal(plain, []byte(l.ID))
				}
			}
			return logins, nil
		})
		if err != nil {
			return fmt.Errorf("re-encrypt saved logins of %s: %w", u.Login, err)
		}
	}
	return nil
}

func (s *Server) storedLogins(ctx context.Context, userID string) []storedLogin {
	var logins []storedLogin
	s.userSetting(ctx, userID, loginsSetting, &logins)
	return logins
}

func (s *Server) changeLogins(ctx context.Context, userID string, change func([]storedLogin) ([]storedLogin, error)) error {
	s.loginsMu.Lock()
	defer s.loginsMu.Unlock()
	logins, err := change(s.storedLogins(ctx, userID))
	if err != nil {
		return err
	}
	return s.setUserSetting(ctx, userID, loginsSetting, logins)
}

func (l storedLogin) sites() []string {
	return append([]string{l.Site}, l.OtherSites...)
}

func (l *storedLogin) learnSite(site string) {
	host := api.LoginHost(site)
	if host == "" || api.LoginServesSite(l.sites(), host) || len(l.OtherSites) >= api.MaxOtherLoginSites {
		return
	}
	l.OtherSites = append(l.OtherSites, host)
}

func loginView(l storedLogin) api.SavedLogin {
	sandboxes := l.Sandboxes
	if sandboxes == nil {
		sandboxes = []string{}
	}
	others := l.OtherSites
	if others == nil {
		others = []string{}
	}
	return api.SavedLogin{ID: l.ID, Site: l.Site, Username: l.Username, HasTOTP: l.HasTOTP, Fields: l.fields(), Filled: l.filled(), Sandboxes: sandboxes, OtherSites: others, Domains: api.LoginSitesDomains(l.sites()...), Label: l.Label, Via: l.Via, CreatedBy: l.CreatedBy, CreatedAt: l.CreatedAt, RefreshedAt: l.RefreshedAt}
}

func otherSites(site string, given []string) ([]string, error) {
	others, err := api.NormalizeOtherLoginSites(site, given)
	if err != nil {
		return nil, failWith(http.StatusBadRequest, err.Error())
	}
	return others, nil
}

func normalizeTOTP(raw string) (string, error) {
	totp := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	if totp == "" {
		return "", nil
	}
	if _, err := totpCode(totp, time.Now()); err != nil {
		return "", failWith(http.StatusBadRequest, "that is not a 2FA setup key: copy the key shown under the QR code (letters A–Z and digits 2–7), not the six-digit code")
	}
	return totp, nil
}

func cleanFieldValue(f api.LoginField, raw string) (string, error) {
	switch f.Kind {
	case api.FieldTOTP:
		return normalizeTOTP(raw)
	case api.FieldText:
		return strings.TrimSpace(raw), nil
	}
	return raw, nil
}

func cleanLoginValues(fields []api.LoginField, given map[string]string) (map[string]string, error) {
	values := map[string]string{}
	for _, f := range fields {
		value, err := cleanFieldValue(f, given[f.Name])
		if err != nil {
			return nil, err
		}
		if value == "" {
			if !f.Optional {
				return nil, failWith(http.StatusBadRequest, "enter the "+strings.ToLower(f.Label))
			}
			continue
		}
		values[f.Name] = value
	}
	return values, nil
}

func (s *Server) newLogin(site string, fields []api.LoginField, given map[string]string, sandboxes []string) (storedLogin, error) {
	if site == "" {
		return storedLogin{}, failWith(http.StatusBadRequest, "site is required, for example github.com")
	}
	fields, err := api.NormalizeLoginFields(fields)
	if err != nil {
		return storedLogin{}, failWith(http.StatusBadRequest, err.Error())
	}
	values, err := cleanLoginValues(fields, given)
	if err != nil {
		return storedLogin{}, err
	}
	if sandboxes == nil {
		sandboxes = []string{}
	}
	l := storedLogin{ID: "lg_" + randomID(10), Site: api.LoginHost(site), Sandboxes: sandboxes, CreatedAt: time.Now().UTC()}
	l.setValues(fields, values)
	l.Sealed, err = s.sealLogin(l.ID, loginSecrets{Values: values})
	return l, err
}

func (s *Server) saveLogin(ctx context.Context, userID, sandboxID string, req api.SiteLoginRequest, in api.SiteLoginAnswer) (api.SavedLogin, error) {
	var out api.SavedLogin
	err := s.changeLogins(ctx, userID, func(logins []storedLogin) ([]storedLogin, error) {
		if in.LoginID != "" {
			i := slices.IndexFunc(logins, func(l storedLogin) bool { return l.ID == in.LoginID })
			if i < 0 {
				return nil, failWith(http.StatusNotFound, "saved login not found")
			}
			if !slices.Contains(logins[i].Sandboxes, sandboxID) {
				logins[i].Sandboxes = append(logins[i].Sandboxes, sandboxID)
			}
			logins[i].learnSite(req.Site)
			out = loginView(logins[i])
			return logins, nil
		}
		l, err := s.newLogin(req.Site, req.Fields, in.FieldValues(), []string{sandboxID})
		if err != nil {
			return nil, err
		}
		out = loginView(l)
		if !in.Save {
			s.ephemeralLogins.Store(l.ID, l)
			return logins, nil
		}
		return append(logins, l), nil
	})
	return out, err
}

func (s *Server) findLogin(ctx context.Context, userID, id string) (storedLogin, bool) {
	for _, l := range s.storedLogins(ctx, userID) {
		if l.ID == id {
			return l, true
		}
	}
	if v, ok := s.ephemeralLogins.Load(id); ok {
		return v.(storedLogin), true
	}
	return storedLogin{}, false
}

func (s *Server) markLoginRefreshed(ctx context.Context, userID, id string) {
	s.changeLogins(ctx, userID, func(logins []storedLogin) ([]storedLogin, error) {
		now := time.Now().UTC()
		for i := range logins {
			if logins[i].ID == id {
				logins[i].RefreshedAt = &now
			}
		}
		return logins, nil
	})
}

func totpCode(secret string, now time.Time) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(secret, "="))
	if err != nil || len(key) == 0 {
		return "", errors.New("invalid TOTP secret")
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(now.Unix()/totpStep))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", code%1000000), nil
}

func (s *Server) ownedSandboxIDs(ctx context.Context, userID string) map[string]bool {
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return nil
	}
	ids := map[string]bool{}
	for _, rec := range recs {
		if rec.UserID == userID && !rec.TemplateCopy() {
			ids[rec.ID] = true
		}
	}
	return ids
}

func withLiveSandboxes(l api.SavedLogin, live map[string]bool) api.SavedLogin {
	if live == nil {
		return l
	}
	l.Sandboxes = slices.DeleteFunc(slices.Clone(l.Sandboxes), func(id string) bool { return !live[id] })
	return l
}

func requireOwnAccount(w http.ResponseWriter, r *http.Request) bool {
	if principalFrom(r.Context()).scoped() {
		writeError(w, http.StatusForbidden, "saved logins are managed from the dashboard or the user's own ent CLI")
		return false
	}
	return true
}

func (s *Server) handleListLogins(w http.ResponseWriter, r *http.Request) {
	if !requireOwnAccount(w, r) {
		return
	}
	userID := currentUserID(r)
	live := s.ownedSandboxIDs(r.Context(), userID)
	out := []api.SavedLogin{}
	for _, l := range s.storedLogins(r.Context(), userID) {
		out = append(out, withLiveSandboxes(loginView(l), live))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) checkGrantable(ctx context.Context, userID string, sandboxes []string) error {
	live := s.ownedSandboxIDs(ctx, userID)
	for _, id := range sandboxes {
		if !live[id] {
			return failWith(http.StatusBadRequest, "no sandbox of yours has the id "+id)
		}
		if rec, err := s.store.Sandbox(ctx, id); err == nil && rec.Clean {
			return failWith(http.StatusBadRequest, rec.Name+" is a clean sandbox: saved logins never reach it")
		}
	}
	return nil
}

func (s *Server) handleCreateLogin(w http.ResponseWriter, r *http.Request) {
	if !requireOwnAccount(w, r) {
		return
	}
	var in api.SavedLoginCreate
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	userID := currentUserID(r)
	if err := s.checkGrantable(r.Context(), userID, in.Sandboxes); err != nil {
		writeFailure(w, err)
		return
	}
	others, err := otherSites(in.Site, in.OtherSites)
	if err != nil {
		writeFailure(w, err)
		return
	}
	fields := in.Fields
	via := ""
	if in.Via != "" {
		v, err := viaHost(in.Site, in.Via)
		if err != nil {
			writeFailure(w, err)
			return
		}
		via, fields = v, api.ViaLoginFields()
	}
	var out api.SavedLogin
	err = s.changeLogins(r.Context(), userID, func(logins []storedLogin) ([]storedLogin, error) {
		l, err := s.newLogin(in.Site, fields, api.LegacyValues(in.Values, in.Username, in.Password, in.TOTP), slices.Compact(slices.Sorted(slices.Values(in.Sandboxes))))
		if err != nil {
			return nil, err
		}
		l.Via = via
		l.OtherSites = others
		out = loginView(l)
		return append(logins, l), nil
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleUpdateLogin(w http.ResponseWriter, r *http.Request) {
	if !requireOwnAccount(w, r) {
		return
	}
	var in api.SavedLoginUpdate
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("lid")
	var out api.SavedLogin
	err := s.changeLogins(r.Context(), currentUserID(r), func(logins []storedLogin) ([]storedLogin, error) {
		i := slices.IndexFunc(logins, func(l storedLogin) bool { return l.ID == id })
		if i < 0 {
			return nil, failWith(http.StatusNotFound, "saved login not found")
		}
		l := &logins[i]
		if in.OtherSites != nil {
			others, err := otherSites(l.Site, *in.OtherSites)
			if err != nil {
				return nil, err
			}
			l.OtherSites = others
		}
		changes := updateValues(in)
		if len(changes) > 0 {
			secrets, err := s.openLogin(*l)
			if err != nil {
				return nil, failWith(http.StatusInternalServerError, "could not unseal the login")
			}
			values := maps.Clone(secrets.values(*l))
			for name, raw := range changes {
				f, ok := l.field(name)
				if !ok {
					return nil, failWith(http.StatusBadRequest, "this login has no field "+name)
				}
				value, err := cleanFieldValue(f, raw)
				if err != nil {
					return nil, err
				}
				if value == "" && !f.Optional {
					return nil, failWith(http.StatusBadRequest, "the "+strings.ToLower(f.Label)+" cannot be empty")
				}
				if value == "" {
					delete(values, name)
				} else {
					values[name] = value
				}
			}
			l.setValues(l.fields(), values)
			if l.Sealed, err = s.sealLogin(l.ID, loginSecrets{Values: values}); err != nil {
				return nil, err
			}
		}
		out = loginView(*l)
		return logins, nil
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, withLiveSandboxes(out, s.ownedSandboxIDs(r.Context(), currentUserID(r))))
}

func updateValues(in api.SavedLoginUpdate) map[string]string {
	changes := maps.Clone(in.Values)
	if changes == nil {
		changes = map[string]string{}
	}
	for name, value := range map[string]*string{api.FieldUsername: in.Username, api.FieldPassword: in.Password, api.FieldTOTP: in.TOTP} {
		if _, set := changes[name]; value != nil && !set {
			changes[name] = *value
		}
	}
	return changes
}

func (s *Server) handleGrantLoginSandbox(w http.ResponseWriter, r *http.Request) {
	if !requireOwnAccount(w, r) {
		return
	}
	id, sandboxID := r.PathValue("lid"), r.PathValue("sid")
	userID := currentUserID(r)
	if err := s.checkGrantable(r.Context(), userID, []string{sandboxID}); err != nil {
		writeFailure(w, err)
		return
	}
	err := s.changeLogins(r.Context(), userID, func(logins []storedLogin) ([]storedLogin, error) {
		i := slices.IndexFunc(logins, func(l storedLogin) bool { return l.ID == id })
		if i < 0 {
			return nil, failWith(http.StatusNotFound, "saved login not found")
		}
		if !slices.Contains(logins[i].Sandboxes, sandboxID) {
			logins[i].Sandboxes = append(logins[i].Sandboxes, sandboxID)
		}
		return logins, nil
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteLogin(w http.ResponseWriter, r *http.Request) {
	if !requireOwnAccount(w, r) {
		return
	}
	id := r.PathValue("lid")
	found := false
	err := s.changeLogins(r.Context(), currentUserID(r), func(logins []storedLogin) ([]storedLogin, error) {
		return slices.DeleteFunc(logins, func(l storedLogin) bool {
			found = found || l.ID == id
			return l.ID == id
		}), nil
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "saved login not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRevokeLoginSandbox(w http.ResponseWriter, r *http.Request) {
	if !requireOwnAccount(w, r) {
		return
	}
	id, sandboxID := r.PathValue("lid"), r.PathValue("sid")
	err := s.changeLogins(r.Context(), currentUserID(r), func(logins []storedLogin) ([]storedLogin, error) {
		for i := range logins {
			if logins[i].ID == id {
				logins[i].Sandboxes = slices.DeleteFunc(logins[i].Sandboxes, func(sb string) bool { return sb == sandboxID })
			}
		}
		return logins, nil
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMetaListLogins(w http.ResponseWriter, r *http.Request) {
	rec := metaSandbox(r)
	type grant struct {
		ID         string           `json:"id"`
		Site       string           `json:"site"`
		HasTOTP    bool             `json:"hasTotp"`
		Fields     []api.LoginField `json:"fields"`
		Via        string           `json:"via,omitempty"`
		Account    string           `json:"account,omitempty"`
		OtherSites []string         `json:"otherSites,omitempty"`
	}
	out := []grant{}
	for _, l := range s.storedLogins(r.Context(), rec.UserID) {
		if slices.Contains(l.Sandboxes, rec.ID) {
			g := grant{ID: l.ID, Site: l.Site, HasTOTP: l.HasTOTP, Fields: l.filledFields(), Via: l.Via, OtherSites: l.OtherSites}
			if l.Via != "" {
				g.Account = l.Username
			}
			out = append(out, g)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMetaLoginSecret(w http.ResponseWriter, r *http.Request) {
	rec := metaSandbox(r)
	l, ok := s.findLogin(r.Context(), rec.UserID, r.PathValue("lid"))
	if !ok || !slices.Contains(l.Sandboxes, rec.ID) {
		writeError(w, http.StatusNotFound, "no such login for this sandbox")
		return
	}
	f, ok := l.field(r.PathValue("field"))
	if !ok {
		writeError(w, http.StatusBadRequest, "this login has no field "+r.PathValue("field")+"; its fields are "+fieldNames(l.filledFields()))
		return
	}
	secrets, err := s.openLogin(l)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not unseal the login")
		return
	}
	value := secrets.values(l)[f.Name]
	if value == "" {
		writeError(w, http.StatusNotFound, "this login has no "+strings.ToLower(f.Label)+"; its fields are "+fieldNames(l.filledFields()))
		return
	}
	if f.Kind == api.FieldTOTP {
		if value, err = totpCode(value, time.Now()); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if f.Kind == api.FieldSecret {
		s.markLoginRefreshed(context.WithoutCancel(r.Context()), rec.UserID, l.ID)
	}
	writeJSON(w, http.StatusOK, api.SavedLoginSecret{Value: value, Kind: f.Kind, Domains: api.LoginSitesDomains(l.sites()...)})
}

func fieldNames(fields []api.LoginField) string {
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.Name
	}
	return strings.Join(names, ", ")
}

func viaHost(site, via string) (string, error) {
	p, ok := api.SignInProviderFor(via)
	if !ok {
		names := make([]string, len(api.SignInProviders))
		for i, p := range api.SignInProviders {
			names[i] = p.Host
		}
		return "", failWith(http.StatusBadRequest, "via must be one of "+strings.Join(names, ", "))
	}
	if api.LoginHost(site) == p.Host {
		return "", failWith(http.StatusBadRequest, "a login cannot sign in with its own site; save the "+p.Name+" password as a normal login")
	}
	return p.Host, nil
}

func (l storedLogin) account() string {
	if l.Via == "" {
		return ""
	}
	return l.Username
}
