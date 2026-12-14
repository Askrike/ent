package server

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	vapidSetting  = "push_vapid"
	pushRecordLen = 4096
)

var errSubscriptionGone = errors.New("push subscription is gone")

type vapidKeys struct {
	Private string `json:"private"`
	Public  string `json:"public"`
}

type pushTarget struct {
	Endpoint string
	P256dh   string
	Auth     string
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func unb64(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

func newVAPIDKeys() (vapidKeys, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return vapidKeys{}, err
	}
	return vapidKeys{Private: b64(key.Bytes()), Public: b64(key.PublicKey().Bytes())}, nil
}

func (s *Server) vapid(ctx context.Context) (vapidKeys, error) {
	s.push.vapid.Lock()
	defer s.push.vapid.Unlock()
	var keys vapidKeys
	if found, err := s.store.SettingJSON(ctx, vapidSetting, &keys); err != nil {
		return keys, err
	} else if found && keys.Private != "" {
		return keys, nil
	}
	keys, err := newVAPIDKeys()
	if err != nil {
		return keys, err
	}
	return keys, s.store.SetSettingJSON(ctx, vapidSetting, keys)
}

func vapidSigner(keys vapidKeys) (*ecdsa.PrivateKey, error) {
	raw, err := unb64(keys.Private)
	if err != nil {
		return nil, err
	}
	return ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
}

func vapidJWT(keys vapidKeys, endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	signer, err := vapidSigner(keys)
	if err != nil {
		return "", err
	}
	header := b64([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{
		"aud": u.Scheme + "://" + u.Host,
		"exp": now.Add(12 * time.Hour).Unix(),
		"sub": subject,
	})
	unsigned := header + "." + b64(claims)
	digest := sha256.Sum256([]byte(unsigned))
	r, sig, err := ecdsa.Sign(rand.Reader, signer, digest[:])
	if err != nil {
		return "", err
	}
	raw := make([]byte, 64)
	r.FillBytes(raw[:32])
	sig.FillBytes(raw[32:])
	return unsigned + "." + b64(raw), nil
}

func encryptPush(target pushTarget, payload []byte) ([]byte, error) {
	uaPublicRaw, err := unb64(target.P256dh)
	if err != nil {
		return nil, fmt.Errorf("p256dh: %w", err)
	}
	authSecret, err := unb64(target.Auth)
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	uaPublic, err := ecdh.P256().NewPublicKey(uaPublicRaw)
	if err != nil {
		return nil, fmt.Errorf("p256dh: %w", err)
	}
	asPrivate, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return sealPush(asPrivate, uaPublic, authSecret, salt, payload)
}

func sealPush(asPrivate *ecdh.PrivateKey, uaPublic *ecdh.PublicKey, authSecret, salt, payload []byte) ([]byte, error) {
	if len(payload)+17+16 > pushRecordLen {
		return nil, errors.New("push payload too large")
	}
	shared, err := asPrivate.ECDH(uaPublic)
	if err != nil {
		return nil, err
	}
	asPublic := asPrivate.PublicKey().Bytes()
	keyInfo := append(append([]byte("WebPush: info\x00"), uaPublic.Bytes()...), asPublic...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	body.Write(salt)
	binary.Write(&body, binary.BigEndian, uint32(pushRecordLen))
	body.WriteByte(byte(len(asPublic)))
	body.Write(asPublic)
	body.Write(gcm.Seal(nil, nonce, append(append([]byte{}, payload...), 2), nil))
	return body.Bytes(), nil
}

func (s *Server) sendPush(ctx context.Context, target pushTarget, payload []byte) error {
	keys, err := s.vapid(ctx)
	if err != nil {
		return err
	}
	body, err := encryptPush(target, payload)
	if err != nil {
		return err
	}
	jwt, err := vapidJWT(keys, target.Endpoint, s.cfg.BaseURL, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", "3600")
	req.Header.Set("Urgency", "high")
	req.Header.Set("Authorization", "vapid t="+jwt+", k="+keys.Public)
	resp, err := pushHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return errSubscriptionGone
	case resp.StatusCode >= 300:
		return fmt.Errorf("push service answered %s", resp.Status)
	}
	return nil
}
