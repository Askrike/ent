package server

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	setupClaimCookie = "bat_setup_claim"
	setupClaimTTL    = 24 * time.Hour
)

var errNotSetUp = errors.New("this server is still being set up: the person setting it up signs in first, from the browser they created its GitHub App in")

func (s *Server) setupToken() string {
	return s.sign("setup-link")
}

func (s *Server) setupLink() string {
	return s.cfg.BaseURL + "/setup?token=" + s.setupToken()
}

func (s *Server) validSetupToken(token string) bool {
	return token != "" && hmac.Equal([]byte(token), []byte(s.setupToken()))
}

func (s *Server) announceSetupLink(ctx context.Context) {
	if !s.setupRequired(ctx) {
		return
	}
	fmt.Fprintf(os.Stderr, "\n  ent is not set up yet. Open this link to set it up:\n\n    %s\n\n", s.setupLink())
}

func (s *Server) grantSetupClaim(w http.ResponseWriter) {
	exp := strconv.FormatInt(time.Now().Add(setupClaimTTL).Unix(), 10)
	http.SetCookie(w, &http.Cookie{
		Name:     setupClaimCookie,
		Value:    exp + "." + s.sign("setup-claim", exp),
		Path:     "/",
		HttpOnly: true,
		Secure:   s.base.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(setupClaimTTL.Seconds()),
	})
}

func (s *Server) holdsSetupClaim(r *http.Request) bool {
	c, err := r.Cookie(setupClaimCookie)
	return err == nil && s.validState(c.Value, "setup-claim")
}

func (s *Server) mayClaimAdmin(ctx context.Context, r *http.Request, login string) error {
	if pin := s.cfg.AdminGitHub; pin != "" {
		if strings.EqualFold(pin, login) {
			return nil
		}
		return fmt.Errorf("@%s is not the admin of this server; the admin has to sign in first", login)
	}
	if s.holdsSetupClaim(r) {
		return nil
	}
	if app, ok := s.githubApp(ctx); ok && app.OwnerType == "User" && strings.EqualFold(app.Owner, login) {
		return nil
	}
	return errNotSetUp
}

func (s *Server) awaitingFirstAdmin(ctx context.Context) bool {
	n, err := s.store.CountUsers(ctx)
	return err == nil && n == 0
}

func (s *Server) firstSignInURL() string {
	return s.cfg.BaseURL + "/auth/github?next=" + url.QueryEscape("/sandboxes")
}

func openOffline(cfg Config) (*Server, error) {
	base, err := url.Parse(strings.TrimRight(cfg.BaseURL, "/"))
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("invalid base URL %q: pass --url or set BAT_PUBLIC_URL", cfg.BaseURL)
	}
	cfg.BaseURL = base.String()
	st, err := store.OpenWithSecretKey(cfg.DataDir, cfg.SecretKeyFile)
	if err != nil {
		return nil, err
	}
	secret, err := loadSecret(context.Background(), st)
	if err != nil {
		st.Close()
		return nil, err
	}
	return &Server{cfg: cfg, store: st, secret: secret, base: base}, nil
}

func SetupLink(ctx context.Context, cfg Config) (string, error) {
	o, err := openOffline(cfg)
	if err != nil {
		return "", err
	}
	defer o.Close()
	if !o.setupRequired(ctx) {
		return "", errors.New("this server is already set up; sign in at " + o.cfg.BaseURL)
	}
	return o.setupLink(), nil
}

func WorkerJoinCommand(ctx context.Context, cfg Config) (string, error) {
	o, err := openOffline(cfg)
	if err != nil {
		return "", err
	}
	defer o.Close()
	raw := "batjoin_" + randomHex(20)
	now := time.Now().UTC()
	t := api.JoinToken{ID: randomID(10), Token: raw, CreatedAt: now, ExpiresAt: now.Add(joinTokenTTL)}
	if err := o.store.CreateJoinToken(ctx, t, hashToken(raw)); err != nil {
		return "", err
	}
	return o.joinCommand(raw), nil
}
