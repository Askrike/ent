package worker

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func ubuntuSumsFixture(t *testing.T) (sums, sig []byte) {
	t.Helper()
	sums, err := os.ReadFile(filepath.Join("testdata", "ubuntu-sums", "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	sig, err = os.ReadFile(filepath.Join("testdata", "ubuntu-sums", "SHA256SUMS.gpg"))
	if err != nil {
		t.Fatal(err)
	}
	return sums, sig
}

func TestUbuntuSignatureVerifiesWithEmbeddedKey(t *testing.T) {
	sums, sig := ubuntuSumsFixture(t)
	if err := verifyDetachedPGP(ubuntuCloudImageKey, ubuntuCloudImageKeyFingerprint, sums, sig); err != nil {
		t.Fatalf("Ubuntu's own signature does not verify: %v", err)
	}
}

func TestUbuntuSignatureRejectsTamperedSums(t *testing.T) {
	sums, sig := ubuntuSumsFixture(t)
	tampered := bytes.Replace(sums, []byte("04e8f2461a16"), []byte("14e8f2461a16"), 1)
	if bytes.Equal(tampered, sums) {
		t.Fatal("fixture changed: nothing was tampered")
	}
	if err := verifyDetachedPGP(ubuntuCloudImageKey, ubuntuCloudImageKeyFingerprint, tampered, sig); err == nil {
		t.Fatal("a tampered SHA256SUMS passed the signature check")
	}
	badSig, err := dearmorPGP(sig)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyDetachedPGP(ubuntuCloudImageKey, ubuntuCloudImageKeyFingerprint, sums, badSig); err != nil {
		t.Fatalf("the dearmored signature does not verify: %v", err)
	}
	badSig[len(badSig)-10] ^= 0xff
	if err := verifyDetachedPGP(ubuntuCloudImageKey, ubuntuCloudImageKeyFingerprint, sums, badSig); err == nil {
		t.Fatal("a corrupted signature passed")
	}
}

func TestUbuntuSignatureNeedsThePinnedKey(t *testing.T) {
	sums, sig := ubuntuSumsFixture(t)
	if err := verifyDetachedPGP(ubuntuCloudImageKey, "0000000000000000000000000000000000000000", sums, sig); err == nil {
		t.Fatal("verified against a fingerprint that is not in the keyring")
	}
	if err := verifyDetachedPGP(nil, ubuntuCloudImageKeyFingerprint, sums, sig); err == nil {
		t.Fatal("verified with an empty keyring")
	}
}

func TestLookupSHA256Sums(t *testing.T) {
	sums, _ := ubuntuSumsFixture(t)
	got, err := lookupSHA256Sums(sums, "noble-server-cloudimg-amd64.img")
	if err != nil || got != "04e8f2461a16a44e78a370284471f29616cdd9baf1893df25807b71f985b6c94" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := lookupSHA256Sums(sums, "noble-server-cloudimg-amd64"); err == nil {
		t.Fatal("a prefix of a listed name matched")
	}
}

func TestCheckSHA256(t *testing.T) {
	sum := "04e8f2461a16a44e78a370284471f29616cdd9baf1893df25807b71f985b6c94"
	if err := checkSHA256(sum, sum); err != nil {
		t.Fatal(err)
	}
	if err := checkSHA256(sum, ""); err == nil {
		t.Fatal("an empty expected sum passed")
	}
	if err := checkSHA256("", sum); err == nil {
		t.Fatal("a mismatch passed")
	}
}

func TestHostDependenciesArePinnedForTheirVersions(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		if !validSHA256(cloudHypervisorSHA256[CloudHypervisorVer][arch]) {
			t.Errorf("CloudHypervisorVer is %s but cloudHypervisorSHA256 has no sha256 for it on %s", CloudHypervisorVer, arch)
		}
		if !validSHA256(firmwareSHA256[FirmwareTag][arch]) {
			t.Errorf("FirmwareTag is %s but firmwareSHA256 has no sha256 for it on %s", FirmwareTag, arch)
		}
	}
}
