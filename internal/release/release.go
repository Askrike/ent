package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var PublicKey = ""

const SignatureSuffix = ".sig"

var ErrUnsigned = errors.New("release signature missing or invalid")

func Enabled() bool { return strings.TrimSpace(PublicKey) != "" }

func message(name string, data []byte) []byte {
	sum := sha256.Sum256(data)
	return []byte("ent-release-v1\n" + name + "\n" + hex.EncodeToString(sum[:]) + "\n")
}

func decodeKey(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.TrimSpace(s))
}

func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	b, err := decodeKey(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("a release public key is 32 bytes of base64")
	}
	return ed25519.PublicKey(b), nil
}

func ParsePrivateKey(s string) (ed25519.PrivateKey, error) {
	b, err := decodeKey(s)
	if err != nil {
		return nil, errors.New("the release signing key is not base64")
	}
	switch len(b) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(b), nil
	case ed25519.PrivateKeySize:
		key := ed25519.PrivateKey(b)
		if !ed25519.NewKeyFromSeed(key.Seed()).Equal(key) {
			return nil, errors.New("the release signing key is corrupt")
		}
		return key, nil
	}
	return nil, errors.New("the release signing key must be a 32-byte ed25519 seed in base64")
}

func GenerateKey() (private, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(priv.Seed()), base64.StdEncoding.EncodeToString(pub), nil
}

func PublicKeyOf(priv ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
}

func Sign(priv ed25519.PrivateKey, name string, data []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, message(name, data))) + "\n")
}

func VerifyWith(publicKey, name string, data, signature []byte) error {
	pub, err := ParsePublicKey(publicKey)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signature)))
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, message(name, data), sig) {
		return fmt.Errorf("%w for %s", ErrUnsigned, name)
	}
	return nil
}

func Verify(name string, data, signature []byte) error {
	if !Enabled() {
		return nil
	}
	return VerifyWith(PublicKey, name, data, signature)
}
