package browsercookies

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"database/sql"
	"encoding/binary"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/pbkdf2"
)

func encryptV10(t *testing.T, plain []byte) []byte {
	t.Helper()
	key := pbkdf2.Key([]byte("peanuts"), []byte("saltysalt"), 1, 16, sha1.New)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, _ := aes.NewCipher(key)
	out := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, bytes.Repeat([]byte(" "), aes.BlockSize)).CryptBlocks(out, plain)
	return append([]byte("v10"), out...)
}

func TestReadChromiumDecryptsAndFiltersByDomain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Cookies")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TABLE meta (key TEXT, value TEXT)`)
	db.Exec(`INSERT INTO meta VALUES ('version', '24')`)
	db.Exec(`CREATE TABLE cookies (host_key TEXT, name TEXT, path TEXT, is_secure INT, is_httponly INT, has_expires INT, expires_utc INT, samesite INT, value TEXT, encrypted_value BLOB)`)
	hashed := append(bytes.Repeat([]byte{7}, 32), []byte("session-value")...)
	db.Exec(`INSERT INTO cookies VALUES ('.example.test', 'sid', '/', 1, 1, 1, 13400000000000000, 1, '', ?)`, encryptV10(t, hashed))
	db.Exec(`INSERT INTO cookies VALUES ('other.test', 'x', '/', 0, 0, 0, 0, 0, 'plain', x'')`)
	db.Close()

	cookies, err := readChromium(Source{Browser: "Chrome", Path: path, kind: chromium}, []string{"example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cookies) != 1 || cookies[0].Name != "sid" || cookies[0].Value != "session-value" || !cookies[0].HTTPOnly || cookies[0].SameSite != "Lax" {
		t.Fatalf("got %+v", cookies)
	}
	if cookies[0].Expires < 1.7e9 {
		t.Fatalf("expiry not converted to unix seconds: %v", cookies[0].Expires)
	}
}

func TestReadFirefox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.sqlite")
	db, _ := sql.Open("sqlite", path)
	db.Exec(`CREATE TABLE moz_cookies (host TEXT, name TEXT, value TEXT, path TEXT, expiry INT, isSecure INT, isHttpOnly INT, sameSite INT)`)
	db.Exec(`INSERT INTO moz_cookies VALUES ('www.example.test', 'a', 'b', '/', 1900000000000, 1, 0, 2)`)
	db.Close()
	cookies, err := readFirefox(path, []string{"example.test"})
	if err != nil || len(cookies) != 1 || cookies[0].Expires != 1900000000 || cookies[0].SameSite != "Strict" {
		t.Fatalf("got %+v, %v", cookies, err)
	}
}

func TestParseBinaryCookies(t *testing.T) {
	rec := make([]byte, 56)
	strs := []string{".example.test", "sid", "/", "value-1"}
	offsets := []int{16, 20, 24, 28}
	for i, s := range strs {
		binary.LittleEndian.PutUint32(rec[offsets[i]:], uint32(len(rec)))
		rec = append(rec, append([]byte(s), 0)...)
	}
	binary.LittleEndian.PutUint32(rec[0:], uint32(len(rec)))
	binary.LittleEndian.PutUint32(rec[8:], 5)
	binary.LittleEndian.PutUint64(rec[40:], math.Float64bits(800000000))
	page := make([]byte, 12)
	binary.BigEndian.PutUint32(page[0:], 0x100)
	binary.LittleEndian.PutUint32(page[4:], 1)
	binary.LittleEndian.PutUint32(page[8:], 12)
	page = append(page, rec...)
	file := []byte("cook")
	file = binary.BigEndian.AppendUint32(file, 1)
	file = binary.BigEndian.AppendUint32(file, uint32(len(page)))
	file = append(file, page...)
	cookies, err := ParseBinaryCookies(file, []string{"example.test"})
	if err != nil || len(cookies) != 1 || cookies[0].Value != "value-1" || !cookies[0].Secure || !cookies[0].HTTPOnly || cookies[0].Expires != 800000000+macEpochOffset {
		t.Fatalf("got %+v, %v", cookies, err)
	}
}

func TestDecryptChromiumOpensWindowsAESGCMCookies(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := bytes.Repeat([]byte{3}, gcm.NonceSize())
	plain := append(bytes.Repeat([]byte{7}, 32), []byte("windows-session")...)
	enc := append(append([]byte("v10"), nonce...), gcm.Seal(nil, nonce, plain, nil)...)
	got, err := decryptChromium(enc, [][]byte{key}, 24)
	if err != nil || got != "windows-session" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestReadChromiumExplainsAppBoundEncryption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Cookies")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`CREATE TABLE meta (key TEXT, value TEXT)`)
	db.Exec(`CREATE TABLE cookies (host_key TEXT, name TEXT, path TEXT, is_secure INT, is_httponly INT, has_expires INT, expires_utc INT, samesite INT, value TEXT, encrypted_value BLOB)`)
	db.Exec(`INSERT INTO cookies VALUES ('.example.test', 'sid', '/', 1, 1, 0, 0, 1, '', ?)`, append([]byte("v20"), bytes.Repeat([]byte{1}, 40)...))
	db.Close()
	_, err = readChromium(Source{Browser: "Chrome", Path: path, kind: chromium}, []string{"example.test"})
	if err == nil || !strings.Contains(err.Error(), "Firefox") {
		t.Fatalf("got %v", err)
	}
}
