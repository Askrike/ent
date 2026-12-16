package worker

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/release"
)

func TestWantSelfUpdate(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		name                  string
		version, own, offered string
		failed                failedUpdate
		haveFailed, want      bool
	}{
		{name: "a different build", version: "v1", own: "a", offered: "b", want: true},
		{name: "the same build", version: "v1", own: "a", offered: "a"},
		{name: "a dev build never replaces itself", version: "dev", own: "a", offered: "b"},
		{name: "nothing offered", version: "v1", own: "a", offered: ""},
		{name: "this build failed an hour ago", version: "v1", own: "a", offered: "b", failed: failedUpdate{Sum: "b", At: now.Add(-time.Hour)}, haveFailed: true},
		{name: "this build failed long ago", version: "v1", own: "a", offered: "b", failed: failedUpdate{Sum: "b", At: now.Add(-7 * time.Hour)}, haveFailed: true, want: true},
		{name: "another build failed", version: "v1", own: "a", offered: "c", failed: failedUpdate{Sum: "b", At: now}, haveFailed: true, want: true},
	} {
		if got := wantSelfUpdate(c.version, c.own, c.offered, c.failed, c.haveFailed, now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFailedUpdateRoundTrips(t *testing.T) {
	p := Paths{Root: t.TempDir()}
	at := time.Unix(1_800_000_000, 0)
	if err := recordFailedUpdate(p, "abc", at); err != nil {
		t.Fatal(err)
	}
	got, ok := readFailedUpdate(p)
	if !ok || got.Sum != "abc" || !got.At.Equal(at) {
		t.Fatalf("got %+v %v", got, ok)
	}
	for _, bad := range []string{"", "abc", "abc x", " 12"} {
		if _, ok := parseFailedUpdate(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestVerifyWorkerBinaryNeedsASignatureWhenTheBuildHasAKey(t *testing.T) {
	seed, pub, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.StdEncoding.DecodeString(seed)
	priv := ed25519.NewKeyFromSeed(raw)
	data := []byte("worker build")
	sig := release.Sign(priv, "ent-linux-amd64", "v1", data)
	if err := verifyWorkerBinary(pub, "ent-linux-amd64", data, sig, false); err != nil {
		t.Fatalf("a signed build was refused: %v", err)
	}
	for name, c := range map[string]struct {
		data, sig []byte
		file      string
	}{
		"unsigned":       {data, nil, "ent-linux-amd64"},
		"tampered":       {[]byte("other build"), sig, "ent-linux-amd64"},
		"signed as else": {data, sig, "ent-linux-arm64"},
	} {
		if err := verifyWorkerBinary(pub, c.file, c.data, c.sig, true); !errors.Is(err, errUnverifiedWorkerBinary) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestVerifyWorkerBinaryWithoutAKeyNeedsASecureURL(t *testing.T) {
	if err := verifyWorkerBinary("", "ent-linux-amd64", []byte("x"), nil, true); err != nil {
		t.Fatal(err)
	}
	if err := verifyWorkerBinary("", "ent-linux-amd64", []byte("x"), nil, false); !errors.Is(err, errUnverifiedWorkerBinary) {
		t.Fatalf("plain http accepted: %v", err)
	}
}
