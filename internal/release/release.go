package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var PublicKey = ""

const SignatureSuffix = ".sig"

var ErrUnsigned = errors.New("release signature missing or invalid")

func Enabled() bool { return strings.TrimSpace(PublicKey) != "" }

const signatureHeader = "ent-release-v2 "

func message(name, version string, data []byte) []byte {
	sum := sha256.Sum256(data)
	return []byte("ent-release-v2\n" + name + "\n" + version + "\n" + hex.EncodeToString(sum[:]) + "\n")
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

func Sign(priv ed25519.PrivateKey, name, version string, data []byte) []byte {
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, message(name, version, data)))
	return []byte(signatureHeader + version + "\n" + sig + "\n")
}

func parseSignature(signature []byte) (version string, sig []byte, ok bool) {
	head, rest, found := strings.Cut(strings.TrimSpace(string(signature)), "\n")
	if !found || !strings.HasPrefix(head, signatureHeader) {
		return "", nil, false
	}
	version = strings.TrimSpace(strings.TrimPrefix(head, signatureHeader))
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
	if err != nil || version == "" || len(sig) != ed25519.SignatureSize {
		return "", nil, false
	}
	return version, sig, true
}

func VerifyWith(publicKey, name string, data, signature []byte) (string, error) {
	pub, err := ParsePublicKey(publicKey)
	if err != nil {
		return "", err
	}
	version, sig, ok := parseSignature(signature)
	if !ok || !ed25519.Verify(pub, message(name, version, data), sig) {
		return "", fmt.Errorf("%w for %s", ErrUnsigned, name)
	}
	return version, nil
}

func Verify(name string, data, signature []byte) (string, error) {
	if !Enabled() {
		return "", nil
	}
	return VerifyWith(PublicKey, name, data, signature)
}

var ErrDowngrade = errors.New("refusing to install an older release")

func CheckNotOlder(candidate, current string) error {
	c, okc := parseVersion(candidate)
	r, okr := parseVersion(current)
	if !okc || !okr {
		return nil
	}
	for i := range c {
		if c[i] != r[i] {
			if c[i] < r[i] {
				return fmt.Errorf("%w: %s is older than %s", ErrDowngrade, candidate, current)
			}
			return nil
		}
	}
	return nil
}

func ValidVersion(v string) bool {
	_, ok := parseVersion(v)
	return ok
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "-")
	v, _, _ = strings.Cut(v, "+")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
