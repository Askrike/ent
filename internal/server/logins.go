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

	"github.com/anforsm/bat.dev/internal/api"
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
		username := strings.TrimSpace(in.Username)
		if username == "" || in.Password == "" {
			return nil, failWith(http.StatusBadRequest, "username and password are required")
		}
		totp := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(in.TOTP), " ", ""))
		if totp != "" {
			if _, err := totpCode(totp, time.Now()); err != nil {
				return nil, failWith(http.StatusBadRequest, "the 2FA secret is not a valid base32 key")
			}
		}
		l := storedLogin{ID: "lg_" + randomID(10), Site: site, Username: username, HasTOTP: totp != "", Sandboxes: []string{sandboxID}, CreatedAt: time.Now().UTC()}
		sealed, err := s.sealLogin(l.ID, loginSecrets{Password: in.Password, TOTP: totp})
		if err != nil {
			return nil, err
		}
		l.Sealed = sealed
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

func (s *Server) handleListLogins(w http.ResponseWriter, r *http.Request) {
	out := []api.SavedLogin{}
	for _, l := range s.storedLogins(r.Context(), currentUserID(r)) {
		out = append(out, loginView(l))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteLogin(w http.ResponseWriter, r *http.Request) {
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
		writeJSON(w, http.StatusOK, api.SavedLoginSecret{Value: l.Username})
		return
	}
	secrets, err := s.openLogin(l)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not unseal the login")
		return
	}
	switch field {
	case "password":
		writeJSON(w, http.StatusOK, api.SavedLoginSecret{Value: secrets.Password})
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
		writeJSON(w, http.StatusOK, api.SavedLoginSecret{Value: code})
	default:
		writeError(w, http.StatusBadRequest, "field must be username, password or totp")
	}
}
