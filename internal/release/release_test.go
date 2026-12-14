package release

import (
	"errors"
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
	sig := Sign(priv, "bat-linux-amd64", data)
	if err := VerifyWith(pub, "bat-linux-amd64", data, sig); err != nil {
		t.Fatal(err)
	}
	if err := VerifyWith(pub, "bat-linux-arm64", data, sig); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("a signature for another binary name passed: %v", err)
	}
	if err := VerifyWith(pub, "bat-linux-amd64", []byte("binary!"), sig); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("changed data passed: %v", err)
	}
	if err := VerifyWith(pub, "bat-linux-amd64", data, nil); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("a missing signature passed: %v", err)
	}
	_, other, _ := GenerateKey()
	if err := VerifyWith(other, "bat-linux-amd64", data, sig); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("another key's signature passed: %v", err)
	}
}

func TestVerifyFollowsTheBuiltInKey(t *testing.T) {
	saved := PublicKey
	t.Cleanup(func() { PublicKey = saved })
	PublicKey = ""
	if err := Verify("bat-linux-amd64", []byte("x"), nil); err != nil {
		t.Fatalf("a build without a release key checked signatures: %v", err)
	}
	seed, pub, _ := GenerateKey()
	priv, _ := ParsePrivateKey(seed)
	PublicKey = pub
	if err := Verify("bat-linux-amd64", []byte("x"), nil); err == nil {
		t.Fatal("a build with a release key accepted an unsigned binary")
	}
	if err := Verify("bat-linux-amd64", []byte("x"), Sign(priv, "bat-linux-amd64", []byte("x"))); err != nil {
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
