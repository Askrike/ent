package worker

import (
	"bufio"
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	_ "crypto/sha512"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"strings"
)

//go:embed image/ubuntu-cloud-image-key.gpg
var ubuntuCloudImageKey []byte

const ubuntuCloudImageKeyFingerprint = "D2EB44626FDDC30B513D5BB71A5D6C4C7DB87C81"

var errBadChecksum = errors.New("checksum mismatch")

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func validSHA256(sum string) bool {
	if len(sum) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(sum)
	return err == nil
}

func checkSHA256(got, want string) error {
	if !validSHA256(want) {
		return fmt.Errorf("no valid sha256 to check against (%q)", want)
	}
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("%w: got sha256 %s, want %s", errBadChecksum, got, want)
	}
	return nil
}

func lookupSHA256Sums(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}
		if strings.TrimPrefix(fields[1], "*") == name && validSHA256(fields[0]) {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%s is not listed in SHA256SUMS", name)
}

type pgpPacket struct {
	tag  byte
	body []byte
}

func dearmorPGP(b []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(b)
	if !bytes.HasPrefix(trimmed, []byte("-----BEGIN PGP ")) {
		return b, nil
	}
	lines := strings.Split(strings.ReplaceAll(string(trimmed), "\r\n", "\n"), "\n")
	i := 1
	for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
		i++
	}
	var body strings.Builder
	for _, line := range lines[min(i+1, len(lines)):] {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "-----END PGP ") {
			return base64.StdEncoding.DecodeString(body.String())
		}
		if strings.HasPrefix(line, "=") {
			continue
		}
		body.WriteString(line)
	}
	return nil, errors.New("openpgp: armor has no end line")
}

func readPGPPackets(b []byte) ([]pgpPacket, error) {
	b, err := dearmorPGP(b)
	if err != nil {
		return nil, err
	}
	var out []pgpPacket
	for len(b) > 0 {
		ctb := b[0]
		if ctb&0x80 == 0 {
			return nil, errors.New("openpgp: not a packet")
		}
		var tag byte
		var length, header int
		if ctb&0x40 != 0 {
			tag = ctb & 0x3f
			if len(b) < 2 {
				return nil, errors.New("openpgp: truncated header")
			}
			switch l0 := int(b[1]); {
			case l0 < 192:
				length, header = l0, 2
			case l0 < 224:
				if len(b) < 3 {
					return nil, errors.New("openpgp: truncated header")
				}
				length, header = (l0-192)<<8+int(b[2])+192, 3
			case l0 == 255:
				if len(b) < 6 {
					return nil, errors.New("openpgp: truncated header")
				}
				length, header = int(binary.BigEndian.Uint32(b[2:6])), 6
			default:
				return nil, errors.New("openpgp: partial lengths are not supported")
			}
		} else {
			tag = (ctb >> 2) & 0x0f
			sizes := [...]int{1, 2, 4}
			lt := int(ctb & 3)
			if lt == 3 {
				return nil, errors.New("openpgp: indeterminate lengths are not supported")
			}
			n := sizes[lt]
			if len(b) < 1+n {
				return nil, errors.New("openpgp: truncated header")
			}
			for _, c := range b[1 : 1+n] {
				length = length<<8 | int(c)
			}
			header = 1 + n
		}
		if length < 0 || len(b)-header < length {
			return nil, errors.New("openpgp: truncated packet")
		}
		out = append(out, pgpPacket{tag: tag, body: b[header : header+length]})
		b = b[header+length:]
	}
	return out, nil
}

func readMPI(b []byte) ([]byte, []byte, error) {
	if len(b) < 2 {
		return nil, nil, errors.New("openpgp: truncated number")
	}
	n := (int(binary.BigEndian.Uint16(b)) + 7) / 8
	if len(b)-2 < n {
		return nil, nil, errors.New("openpgp: truncated number")
	}
	return b[2 : 2+n], b[2+n:], nil
}

func pgpRSAKey(keyring []byte, fingerprint string) (*rsa.PublicKey, error) {
	packets, err := readPGPPackets(keyring)
	if err != nil {
		return nil, err
	}
	for _, p := range packets {
		if p.tag != 6 && p.tag != 14 {
			continue
		}
		body := p.body
		if len(body) < 6 || body[0] != 4 {
			continue
		}
		h := sha1.New()
		h.Write([]byte{0x99, byte(len(body) >> 8), byte(len(body))})
		h.Write(body)
		if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), fingerprint) {
			continue
		}
		if algo := body[5]; algo != 1 && algo != 3 {
			return nil, fmt.Errorf("openpgp: key %s is not an RSA key", fingerprint)
		}
		n, rest, err := readMPI(body[6:])
		if err != nil {
			return nil, err
		}
		e, _, err := readMPI(rest)
		if err != nil {
			return nil, err
		}
		exp := new(big.Int).SetBytes(e)
		if !exp.IsInt64() || exp.Int64() < 3 || exp.Int64() > 1<<31-1 {
			return nil, errors.New("openpgp: unusable RSA exponent")
		}
		key := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exp.Int64())}
		if key.N.BitLen() < 2048 {
			return nil, errors.New("openpgp: RSA key is too small")
		}
		return key, nil
	}
	return nil, fmt.Errorf("openpgp: key %s is not in the keyring", fingerprint)
}

var pgpHashes = map[byte]crypto.Hash{8: crypto.SHA256, 9: crypto.SHA384, 10: crypto.SHA512}

func verifyPGPSignature(key *rsa.PublicKey, data []byte, body []byte) error {
	if len(body) < 6 || body[0] != 4 {
		return errors.New("openpgp: only version 4 signatures are supported")
	}
	if body[1] != 0x00 {
		return fmt.Errorf("openpgp: signature type %#x is not a binary document signature", body[1])
	}
	if body[2] != 1 && body[2] != 3 {
		return errors.New("openpgp: not an RSA signature")
	}
	hash, ok := pgpHashes[body[3]]
	if !ok {
		return fmt.Errorf("openpgp: hash algorithm %d is not accepted", body[3])
	}
	hashedEnd := 6 + int(binary.BigEndian.Uint16(body[4:6]))
	if len(body) < hashedEnd+2 {
		return errors.New("openpgp: truncated signature")
	}
	unhashedEnd := hashedEnd + 2 + int(binary.BigEndian.Uint16(body[hashedEnd:hashedEnd+2]))
	if len(body) < unhashedEnd+2 {
		return errors.New("openpgp: truncated signature")
	}
	sig, _, err := readMPI(body[unhashedEnd+2:])
	if err != nil {
		return err
	}
	h := hash.New()
	h.Write(data)
	h.Write(body[:hashedEnd])
	trailer := []byte{0x04, 0xff, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(trailer[2:], uint32(hashedEnd))
	h.Write(trailer)
	digest := h.Sum(nil)
	k := key.Size()
	if len(sig) > k {
		return errors.New("openpgp: signature is longer than the key")
	}
	padded := make([]byte, k)
	copy(padded[k-len(sig):], sig)
	return rsa.VerifyPKCS1v15(key, hash, digest, padded)
}

func verifyDetachedPGP(keyring []byte, fingerprint string, data, signature []byte) error {
	key, err := pgpRSAKey(keyring, fingerprint)
	if err != nil {
		return err
	}
	packets, err := readPGPPackets(signature)
	if err != nil {
		return err
	}
	lastErr := errors.New("openpgp: no signature packet")
	for _, p := range packets {
		if p.tag != 2 {
			continue
		}
		if lastErr = verifyPGPSignature(key, data, p.body); lastErr == nil {
			return nil
		}
	}
	return fmt.Errorf("signature check against key %s failed: %w", fingerprint, lastErr)
}
