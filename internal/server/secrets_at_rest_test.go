package server

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/store"
)

func TestSavedLoginsMoveFromTheLoginsKeyToTheSecretKey(t *testing.T) {
	if os.Getenv("ENT_TEST_POSTGRES_URL") != "" {
		t.Skip("writes the legacy logins straight into ent.sqlite")
	}
	dir := t.TempDir()
	cfg := Config{BaseURL: "https://ent.example.com", DataDir: dir, Addr: ":0"}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	alice := addUser(t, s, "alice", false)
	s.Close()
	os.Rename(filepath.Join(dir, store.DataDirKeyFile), filepath.Join(dir, "logins.key"))

	key, _ := os.ReadFile(filepath.Join(dir, "logins.key"))
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	plain, _ := json.Marshal(loginSecrets{Password: "hunter2"})
	legacy := []storedLogin{{ID: "lg1", Site: "old.test", Username: "me", Sealed: aead.Seal(nonce, nonce, plain, []byte("lg1")), CreatedAt: time.Now()}}
	raw, _ := json.Marshal(legacy)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "ent.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)`, store.UserSettingKey(alice.ID, loginsSetting), string(raw)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	login := s.storedLogins(t.Context(), alice.ID)
	if got, err := s.openLogin(login[0]); err != nil || got.Password != "hunter2" {
		t.Fatalf("legacy login after adopting logins.key: %v %v", got, err)
	}
	s.Close()

	outside := filepath.Join(t.TempDir(), "ent-secret-key")
	os.WriteFile(outside, []byte(strings.Repeat("ab", 32)), 0o600)
	cfg.SecretKeyFile = outside
	s, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	os.Remove(filepath.Join(dir, store.DataDirKeyFile))

	s, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	login = s.storedLogins(t.Context(), alice.ID)
	if got, err := s.openLogin(login[0]); err != nil || got.Password != "hunter2" {
		t.Fatalf("login after moving the key out of the data dir: %v %v", got, err)
	}
	db, _ = sql.Open("sqlite", "file:"+filepath.Join(dir, "ent.sqlite"))
	defer db.Close()
	var stored string
	db.QueryRow(`SELECT value FROM settings WHERE key = ?`, store.UserSettingKey(alice.ID, loginsSetting)).Scan(&stored)
	if !store.IsSealed(stored) || strings.Contains(stored, "old.test") {
		t.Fatalf("saved logins are not encrypted as a whole: %q", stored)
	}
}
