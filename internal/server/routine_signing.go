package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/Askrike/ent/internal/api"
)

const (
	signatureHeader       = "X-Hub-Signature-256"
	minWebhookSecretLen   = 8
	maxWebhookSecretLen   = 200
	generatedSecretPrefix = "whs_"
)

func signingKey(triggerID string) string {
	return "signing:" + triggerID
}

func webhookSigningSecret(requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	switch {
	case requested == "":
		return "", nil
	case requested == api.GenerateWebhookSecret:
		return generatedSecretPrefix + randomHex(24), nil
	case len(requested) < minWebhookSecretLen || len(requested) > maxWebhookSecretLen:
		return "", failWith(http.StatusBadRequest, "a webhook secret has 8 to 200 characters; pass random to have one made")
	}
	return requested, nil
}

func webhookSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func validWebhookSignature(secret string, body []byte, header string) bool {
	header = strings.TrimSpace(header)
	if !strings.HasPrefix(header, "sha256=") {
		return false
	}
	return hmac.Equal([]byte(strings.ToLower(header)), []byte(webhookSignature(secret, body)))
}
