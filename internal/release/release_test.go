package release

import (
	"errors"
	"strings"
	"testing"
)

func TestSignAndVerify(t *testing.T) {
	seed, pub, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, err := ParsePrivateKey(seed)
	if err != nil {
		t.Fatal(err)
	}
	if PublicKeyOf(priv) != pub {
		t.Fatal("the public key does not come from the seed")
	}
	data := []byte("binary")
	sig := Sign(priv, "bat-linux-amd64", "v1.2.3", data)
	if _, err := VerifyWith(pub, "bat-linux-amd64", data, sig); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyWith(pub, "bat-linux-arm64", data, sig); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("a signature for another binary name passed: %v", err)
	}
	if _, err := VerifyWith(pub, "bat-linux-amd64", []byte("binary!"), sig); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("changed data passed: %v", err)
	}
	if _, err := VerifyWith(pub, "bat-linux-amd64", data, nil); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("a missing signature passed: %v", err)
	}
	_, other, _ := GenerateKey()
	if _, err := VerifyWith(other, "bat-linux-amd64", data, sig); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("another key's signature passed: %v", err)
	}
}

func TestVerifyFollowsTheBuiltInKey(t *testing.T) {
	saved := PublicKey
	t.Cleanup(func() { PublicKey = saved })
	PublicKey = ""
	if _, err := Verify("bat-linux-amd64", []byte("x"), nil); err != nil {
		t.Fatalf("a build without a release key checked signatures: %v", err)
	}
	seed, pub, _ := GenerateKey()
	priv, _ := ParsePrivateKey(seed)
	PublicKey = pub
	if _, err := Verify("bat-linux-amd64", []byte("x"), nil); err == nil {
		t.Fatal("a build with a release key accepted an unsigned binary")
	}
	if _, err := Verify("bat-linux-amd64", []byte("x"), Sign(priv, "bat-linux-amd64", "v1.2.3", []byte("x"))); err != nil {
		t.Fatal(err)
	}
}

func TestParsePrivateKeyRejectsJunk(t *testing.T) {
	for _, s := range []string{"", "not base64!", "AAAA"} {
		if _, err := ParsePrivateKey(s); err == nil {
			t.Errorf("%q parsed", s)
		}
	}
}

func TestSignatureBindsTheVersion(t *testing.T) {
	seed, pub, _ := GenerateKey()
	priv, _ := ParsePrivateKey(seed)
	data := []byte("binary")
	sig := Sign(priv, "bat-linux-amd64", "v1.4.0", data)
	got, err := VerifyWith(pub, "bat-linux-amd64", data, sig)
	if err != nil || got != "v1.4.0" {
		t.Fatalf("got %q, %v", got, err)
	}
	relabelled := []byte(strings.Replace(string(sig), "v1.4.0", "v9.9.9", 1))
	if _, err := VerifyWith(pub, "bat-linux-amd64", data, relabelled); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("a signature relabelled with another version passed: %v", err)
	}
}

func TestCheckNotOlder(t *testing.T) {
	for _, c := range []struct {
		candidate, current string
		ok                 bool
	}{
		{"v1.4.0", "v1.3.9", true},
		{"v1.4.0", "v1.4.0", true},
		{"v1.3.9", "v1.4.0", false},
		{"v1.10.0", "v1.9.0", true},
		{"v0.9.0", "v1.0.0", false},
		{"v1.4.0", "dev", true},
	} {
		err := CheckNotOlder(c.candidate, c.current)
		if (err == nil) != c.ok {
			t.Errorf("CheckNotOlder(%s, %s) = %v", c.candidate, c.current, err)
		}
	}
	if ValidVersion("dev") || !ValidVersion("v1.2.3") {
		t.Error("ValidVersion")
	}
}
