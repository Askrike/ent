package server

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	loginsSetting = "logins"
	loginsKeyFile = "logins.key"
	totpStep      = 30
)

type storedLogin struct {
	ID          string     `json:"id"`
	Site        string     `json:"site"`
	Username    string     `json:"username"`
	Sealed      []byte     `json:"sealed"`
	HasTOTP     bool       `json:"hasTotp"`
	Sandboxes   []string   `json:"sandboxes"`
	CreatedAt   time.Time  `json:"createdAt"`
	RefreshedAt *time.Time `json:"refreshedAt,omitempty"`
}

type loginSecrets struct {
	Password string `json:"password"`
	TOTP     string `json:"totp,omitempty"`
}

func (s *Server) loginsKey() ([]byte, error) {
	path := filepath.Join(s.cfg.DataDir, loginsKeyFile)
	key, err := os.ReadFile(path)
	if err == nil && len(key) == 32 {
		return key, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key = make([]byte, 32)
	rand.Read(key)
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *Server) loginsAEAD() (cipher.AEAD, error) {
	key, err := s.loginsKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (s *Server) sealLogin(id string, secrets loginSecrets) ([]byte, error) {
	aead, err := s.loginsAEAD()
	if err != nil {
		return nil, err
	}
	plain, _ := json.Marshal(secrets)
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	return aead.Seal(nonce, nonce, plain, []byte(id)), nil
}

func (s *Server) openLogin(l storedLogin) (loginSecrets, error) {
	aead, err := s.loginsAEAD()
	if err != nil {
		return loginSecrets{}, err
	}
	if len(l.Sealed) < aead.NonceSize() {
		return loginSecrets{}, errors.New("sealed login is truncated")
	}
	plain, err := aead.Open(nil, l.Sealed[:aead.NonceSize()], l.Sealed[aead.NonceSize():], []byte(l.ID))
	if err != nil {
		return loginSecrets{}, err
	}
	var out loginSecrets
	err = json.Unmarshal(plain, &out)
	return out, err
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

func loginView(l storedLogin) api.SavedLogin {
	sandboxes := l.Sandboxes
	if sandboxes == nil {
		sandboxes = []string{}
	}
	return api.SavedLogin{ID: l.ID, Site: l.Site, Username: l.Username, HasTOTP: l.HasTOTP, Sandboxes: sandboxes, CreatedAt: l.CreatedAt, RefreshedAt: l.RefreshedAt}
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

func (s *Server) newLogin(site, username, password, totpSecret string, sandboxes []string) (storedLogin, error) {
	username = strings.TrimSpace(username)
	if site == "" {
		return storedLogin{}, failWith(http.StatusBadRequest, "site is required, for example github.com")
	}
	if username == "" || password == "" {
		return storedLogin{}, failWith(http.StatusBadRequest, "username and password are required")
	}
	totp, err := normalizeTOTP(totpSecret)
	if err != nil {
		return storedLogin{}, err
	}
	if sandboxes == nil {
		sandboxes = []string{}
	}
	l := storedLogin{ID: "lg_" + randomID(10), Site: api.LoginHost(site), Username: username, HasTOTP: totp != "", Sandboxes: sandboxes, CreatedAt: time.Now().UTC()}
	l.Sealed, err = s.sealLogin(l.ID, loginSecrets{Password: password, TOTP: totp})
	return l, err
}

func (s *Server) saveLogin(ctx context.Context, userID, sandboxID, site string, in api.SiteLoginAnswer) (api.SavedLogin, error) {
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
			out = loginView(logins[i])
			return logins, nil
		}
		l, err := s.newLogin(site, in.Username, in.Password, in.TOTP, []string{sandboxID})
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
	var out api.SavedLogin
	err := s.changeLogins(r.Context(), userID, func(logins []storedLogin) ([]storedLogin, error) {
		l, err := s.newLogin(in.Site, in.Username, in.Password, in.TOTP, slices.Compact(slices.Sorted(slices.Values(in.Sandboxes))))
		if err != nil {
			return nil, err
		}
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
		if in.Username != nil {
			username := strings.TrimSpace(*in.Username)
			if username == "" {
				return nil, failWith(http.StatusBadRequest, "the username cannot be empty")
			}
			l.Username = username
		}
		if in.Password != nil || in.TOTP != nil {
			secrets, err := s.openLogin(*l)
			if err != nil {
				return nil, failWith(http.StatusInternalServerError, "could not unseal the login")
			}
			if in.Password != nil {
				if *in.Password == "" {
					return nil, failWith(http.StatusBadRequest, "the password cannot be empty")
				}
				secrets.Password = *in.Password
			}
			if in.TOTP != nil {
				if secrets.TOTP, err = normalizeTOTP(*in.TOTP); err != nil {
					return nil, err
				}
			}
			if l.Sealed, err = s.sealLogin(l.ID, secrets); err != nil {
				return nil, err
			}
			l.HasTOTP = secrets.TOTP != ""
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
		ID      string `json:"id"`
		Site    string `json:"site"`
		HasTOTP bool   `json:"hasTotp"`
	}
	out := []grant{}
	for _, l := range s.storedLogins(r.Context(), rec.UserID) {
		if slices.Contains(l.Sandboxes, rec.ID) {
			out = append(out, grant{ID: l.ID, Site: l.Site, HasTOTP: l.HasTOTP})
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
	field := r.PathValue("field")
	if field == "username" {
		writeJSON(w, http.StatusOK, api.SavedLoginSecret{Value: l.Username, Domains: LoginDomains(l.Site)})
		return
	}
	secrets, err := s.openLogin(l)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not unseal the login")
		return
	}
	switch field {
	case "password":
		s.markLoginRefreshed(context.WithoutCancel(r.Context()), rec.UserID, l.ID)
		writeJSON(w, http.StatusOK, api.SavedLoginSecret{Value: secrets.Password, Domains: LoginDomains(l.Site)})
	case "totp":
		if secrets.TOTP == "" {
			writeError(w, http.StatusNotFound, "this login has no 2FA secret")
			return
		}
		code, err := totpCode(secrets.TOTP, time.Now())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, api.SavedLoginSecret{Value: code, Domains: LoginDomains(l.Site)})
	default:
		writeError(w, http.StatusBadRequest, "field must be username, password or totp")
	}
}
