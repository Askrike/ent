package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	billingSignatureHeader = "Ent-Signature"
	billingSignatureMaxAge = 5 * time.Minute
	billingSignatureSkew   = time.Minute
	billingTicketTTL       = time.Minute
	billingCheckpointEvery = 5 * time.Minute
	billingBodyLimit       = 64 << 10
	billingUsagePageMax    = 1000
	billingUnavailable     = "Billing is unavailable, try again in a minute"
	billingMinSecretBytes  = 32
)

var billingAuthorizeWait = 5 * time.Second

type billingClient struct {
	url    string
	secret []byte
	http   *http.Client
}

func loadBilling(rawURL, secretFile string) (*billingClient, error) {
	if rawURL == "" {
		if secretFile != "" {
			return nil, errors.New("--billing-secret-file is set without --billing-url")
		}
		return nil, nil
	}
	u, err := url.Parse(strings.TrimRight(rawURL, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("invalid billing URL %q", rawURL)
	}
	if secretFile == "" {
		return nil, errors.New("--billing-url needs --billing-secret-file (BAT_BILLING_SECRET_FILE) with a shared secret of at least 32 bytes")
	}
	raw, err := os.ReadFile(secretFile)
	if err != nil {
		return nil, fmt.Errorf("billing secret: %w", err)
	}
	secret := bytes.TrimSpace(raw)
	if len(secret) < billingMinSecretBytes {
		return nil, fmt.Errorf("the billing secret in %s is %d bytes; use at least %d, e.g. openssl rand -hex 32", secretFile, len(secret), billingMinSecretBytes)
	}
	return &billingClient{url: u.String(), secret: secret, http: &http.Client{Timeout: billingAuthorizeWait}}, nil
}

func billingMAC(secret []byte, message string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

func signBilling(secret []byte, at time.Time, body []byte) string {
	t := strconv.FormatInt(at.Unix(), 10)
	return "t=" + t + ",v1=" + billingMAC(secret, t+"."+string(body))
}

func verifyBillingSignature(secret []byte, header string, body []byte, now time.Time) error {
	var t, v1 string
	for _, part := range strings.Split(header, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch key {
		case "t":
			t = value
		case "v1":
			v1 = value
		}
	}
	at, err := strconv.ParseInt(t, 10, 64)
	if err != nil || v1 == "" {
		return errors.New("missing or malformed " + billingSignatureHeader)
	}
	signed := time.Unix(at, 0)
	if now.Sub(signed) > billingSignatureMaxAge || signed.Sub(now) > billingSignatureSkew {
		return errors.New("the signature is too old or from the future")
	}
	got, err := hex.DecodeString(v1)
	if err != nil {
		return errors.New("malformed signature")
	}
	want, _ := hex.DecodeString(billingMAC(secret, t+"."+string(body)))
	if !hmac.Equal(got, want) {
		return errors.New("bad signature")
	}
	return nil
}

type billingTicket struct {
	UID   string `json:"uid"`
	Login string `json:"login"`
	Admin bool   `json:"admin"`
	Exp   int64  `json:"exp"`
}

func makeBillingTicket(secret []byte, u api.User, now time.Time) string {
	raw, _ := json.Marshal(billingTicket{UID: u.ID, Login: u.Login, Admin: u.Admin, Exp: now.Add(billingTicketTTL).Unix()})
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + billingMAC(secret, payload)
}

type billingError struct{ msg string }

func (e billingError) Error() string { return e.msg }

func (s *Server) billingRefusal(reason string) billingError {
	return billingError{strings.TrimSpace(reason) + " Manage billing at " + s.cfg.BaseURL + "/billing"}
}

type billingUser struct {
	ID        string    `json:"id"`
	Login     string    `json:"login"`
	Admin     bool      `json:"admin"`
	CreatedAt time.Time `json:"created_at"`
}

type billingSandbox struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Size     string `json:"size"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memory_mb"`
	DiskGB   int    `json:"disk_gb"`
}

type billingRunning struct {
	Count    int `json:"count"`
	CPUs     int `json:"cpus"`
	MemoryMB int `json:"memory_mb"`
}

type billingAuthorizeRequest struct {
	Action  string         `json:"action"`
	User    billingUser    `json:"user"`
	Sandbox billingSandbox `json:"sandbox"`
	Running billingRunning `json:"running"`
}

type billingAuthorizeAnswer struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason"`
}

const (
	billingCreate = "create"
	billingStart  = "start"
	billingFork   = "fork"
)

func runningOf(recs []store.SandboxRecord, except string) billingRunning {
	var r billingRunning
	for _, rec := range recs {
		if rec.ID == except || rec.TemplateCopy() || !allocates(rec.State) {
			continue
		}
		r.Count++
		r.CPUs += rec.CPUs
		r.MemoryMB += rec.MemoryMB
	}
	return r
}

func (s *Server) authorizeRun(ctx context.Context, action, userID string, sb billingSandbox) error {
	if err := s.refuseSuspended(ctx, userID); err != nil {
		return err
	}
	if s.billing == nil {
		return nil
	}
	user, err := s.store.User(ctx, userID)
	if err != nil {
		return err
	}
	recs, err := s.store.ListUserSandboxes(ctx, userID)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(billingAuthorizeRequest{
		Action:  action,
		User:    billingUser{ID: user.ID, Login: user.Login, Admin: user.Admin, CreatedAt: user.CreatedAt.UTC()},
		Sandbox: sb,
		Running: runningOf(recs, sb.ID),
	})
	answer, err := s.billing.authorize(ctx, body)
	if err != nil {
		s.log.Warn("billing authorize failed", "action", action, "user", user.Login, "err", err)
		return s.billingRefusal(billingUnavailable + ".")
	}
	if !answer.Allow {
		reason := answer.Reason
		if strings.TrimSpace(reason) == "" {
			reason = "Billing does not allow this right now."
		}
		return s.billingRefusal(reason)
	}
	return nil
}

func (b *billingClient) authorize(ctx context.Context, body []byte) (billingAuthorizeAnswer, error) {
	var answer billingAuthorizeAnswer
	ctx, cancel := context.WithTimeout(ctx, billingAuthorizeWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url+"/v1/authorize", bytes.NewReader(body))
	if err != nil {
		return answer, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(billingSignatureHeader, signBilling(b.secret, time.Now(), body))
	resp, err := b.http.Do(req)
	if err != nil {
		return answer, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return answer, fmt.Errorf("billing answered %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, billingBodyLimit)).Decode(&answer); err != nil {
		return answer, fmt.Errorf("billing answer: %w", err)
	}
	return answer, nil
}

func billingSandboxOf(rec store.SandboxRecord) billingSandbox {
	return billingSandbox{ID: rec.ID, Name: rec.Name, Size: rec.Size, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB}
}

func (s *Server) billingAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.billing == nil {
			writeError(w, http.StatusForbidden, "billing is not configured on this server")
			return
		}
		header := r.Header.Get(billingSignatureHeader)
		if header == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(publicBodyReadTimeout))
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, billingBodyLimit))
		if err != nil {
			writeError(w, http.StatusBadRequest, "body too large")
			return
		}
		if err := verifyBillingSignature(s.billing.secret, header, body, time.Now()); err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next(w, r)
	}
}

type billingUsagePage struct {
	Segments []store.UsageSegment `json:"segments"`
	Next     int64                `json:"next"`
}

func (s *Server) handleBillingUsage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	after, err := strconv.ParseInt(firstNonEmpty(q.Get("after"), "0"), 10, 64)
	if err != nil || after < 0 {
		writeError(w, http.StatusBadRequest, "after must be a segment id")
		return
	}
	limit, err := strconv.Atoi(firstNonEmpty(q.Get("limit"), strconv.Itoa(billingUsagePageMax)))
	if err != nil || limit < 1 {
		writeError(w, http.StatusBadRequest, "limit must be a positive number")
		return
	}
	limit = min(limit, billingUsagePageMax)
	segs, err := s.store.UsageSegments(r.Context(), after, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	page := billingUsagePage{Segments: segs, Next: after}
	if len(segs) > 0 {
		page.Next = segs[len(segs)-1].ID
	}
	writeJSON(w, http.StatusOK, page)
}

type billingUserView struct {
	ID        string         `json:"id"`
	Login     string         `json:"login"`
	Name      string         `json:"name"`
	CreatedAt time.Time      `json:"created_at"`
	Running   billingRunning `json:"running"`
}

func (s *Server) handleBillingUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	recs, err := s.store.ListUserSandboxes(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, billingUserView{ID: u.ID, Login: u.Login, Name: u.Name, CreatedAt: u.CreatedAt.UTC(), Running: runningOf(recs, "")})
}

type billingStopped struct {
	Stopped []string `json:"stopped"`
}

func (s *Server) handleBillingStopUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	recs, err := s.store.ListUserSandboxes(ctx, u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := billingStopped{Stopped: []string{}}
	for _, rec := range recs {
		if rec.TemplateCopy() || !allocates(rec.State) || rec.State == api.SandboxStopping {
			continue
		}
		_, stopping, err := s.stopSandbox(ctx, rec, false)
		if err != nil {
			s.log.Warn("billing could not stop a sandbox", "sandbox", rec.Name, "err", err)
		}
		if stopping {
			out.Stopped = append(out.Stopped, rec.ID)
		}
	}
	s.log.Info("billing stopped a user's sandboxes", "user", u.Login, "stopped", len(out.Stopped))
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleBillingPortal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.billing == nil {
		writeError(w, http.StatusNotFound, "billing is not configured on this server")
		return
	}
	user := principalFrom(r.Context()).user
	if user.ID == "" {
		writeError(w, http.StatusForbidden, "sign in with your own account to manage billing")
		return
	}
	http.Redirect(w, r, s.billing.url+"/portal?ticket="+makeBillingTicket(s.billing.secret, user, time.Now()), http.StatusFound)
}

func (s *Server) billable(rec store.SandboxRecord) bool {
	return !rec.TemplateCopy() && s.hub.Connected(rec.NodeID)
}

func (s *Server) checkpointUsageLoop(ctx context.Context) {
	tick := time.NewTicker(billingCheckpointEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.store.CheckpointUsage(ctx, time.Now(), s.billable); err != nil {
				s.log.Warn("usage checkpoint failed", "err", err)
			}
		}
	}
}
