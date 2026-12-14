package store

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	SecretKeyFileEnv    = "BAT_SECRET_KEY_FILE"
	DataDirKeyFile      = "secrets.key"
	legacyLoginsKeyFile = "logins.key"
	sealedPrefix        = "enc:v1:"
	secretKeySize       = 32
)

var ErrSealedUnreadable = errors.New("encrypted value cannot be decrypted with the available secret keys")

type secretKey struct {
	id   string
	aead cipher.AEAD
}

type Secrets struct {
	primary secretKey
	retired []secretKey
}

func newSecretKey(raw []byte) (secretKey, error) {
	block, err := aes.NewCipher(raw)
	if err != nil {
		return secretKey{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return secretKey{}, err
	}
	sum := sha256.Sum256(append([]byte("ent secret key id\x00"), raw...))
	return secretKey{id: hex.EncodeToString(sum[:4]), aead: aead}, nil
}

func NewSecrets(primary []byte, retired ...[]byte) (*Secrets, error) {
	key, err := newSecretKey(primary)
	if err != nil {
		return nil, err
	}
	out := &Secrets{primary: key}
	for _, raw := range retired {
		k, err := newSecretKey(raw)
		if err != nil {
			return nil, err
		}
		if k.id != key.id {
			out.retired = append(out.retired, k)
		}
	}
	return out, nil
}

func (s *Secrets) PrimaryKeyID() string {
	return s.primary.id
}

func (s *Secrets) HasRetiredKeys() bool {
	return len(s.retired) > 0
}

func (s *Secrets) keys() []secretKey {
	return append([]secretKey{s.primary}, s.retired...)
}

func (s *Secrets) key(id string) (secretKey, bool) {
	i := slices.IndexFunc(s.keys(), func(k secretKey) bool { return k.id == id })
	if i < 0 {
		return secretKey{}, false
	}
	return s.keys()[i], true
}

func sealWith(k secretKey, plain, aad []byte) []byte {
	nonce := make([]byte, k.aead.NonceSize())
	rand.Read(nonce)
	return k.aead.Seal(nonce, nonce, plain, aad)
}

func openWith(k secretKey, sealed, aad []byte) ([]byte, error) {
	n := k.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("sealed value is truncated")
	}
	return k.aead.Open(nil, sealed[:n], sealed[n:], aad)
}

func (s *Secrets) Seal(plain, aad []byte) []byte {
	return sealWith(s.primary, plain, aad)
}

func (s *Secrets) Open(sealed, aad []byte) (plain []byte, current bool, err error) {
	for i, k := range s.keys() {
		if plain, err := openWith(k, sealed, aad); err == nil {
			return plain, i == 0, nil
		}
	}
	return nil, false, ErrSealedUnreadable
}

func (s *Secrets) SealString(plain string) string {
	return sealedPrefix + s.primary.id + ":" + base64.RawStdEncoding.EncodeToString(sealWith(s.primary, []byte(plain), []byte(sealedPrefix)))
}

func IsSealed(v string) bool {
	return strings.HasPrefix(v, sealedPrefix)
}

func sealedKeyID(v string) (id, payload string, ok bool) {
	rest, found := strings.CutPrefix(v, sealedPrefix)
	if !found {
		return "", "", false
	}
	return strings.Cut(rest, ":")
}

func (s *Secrets) OpenString(v string) (string, error) {
	if !IsSealed(v) {
		return v, nil
	}
	id, payload, ok := sealedKeyID(v)
	if !ok {
		return "", errors.New("malformed encrypted value")
	}
	k, found := s.key(id)
	if !found {
		return "", fmt.Errorf("value was encrypted with secret key %s, which is not loaded", id)
	}
	sealed, err := base64.RawStdEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("malformed encrypted value: %w", err)
	}
	plain, err := openWith(k, sealed, []byte(sealedPrefix))
	if err != nil {
		return "", fmt.Errorf("decrypt value with secret key %s: %w", id, err)
	}
	return string(plain), nil
}

func (s *Secrets) sealedWithPrimary(v string) bool {
	id, _, ok := sealedKeyID(v)
	return ok && id == s.primary.id
}

func ParseSecretKey(data []byte) ([]byte, error) {
	if len(data) == secretKeySize {
		return data, nil
	}
	text := bytes.TrimSpace(data)
	if len(text) == 2*secretKeySize {
		if key, err := hex.DecodeString(string(text)); err == nil {
			return key, nil
		}
	}
	if key, err := base64.StdEncoding.DecodeString(string(text)); err == nil && len(key) == secretKeySize {
		return key, nil
	}
	return nil, fmt.Errorf("a secret key must be %d raw bytes, %d hex characters or base64 of %d bytes (create one with: openssl rand -hex 32)", secretKeySize, 2*secretKeySize, secretKeySize)
}

func readSecretKey(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := ParseSecretKey(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return key, nil
}

func createSecretKey(path string) ([]byte, error) {
	key := make([]byte, secretKeySize)
	rand.Read(key)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return readSecretKey(path)
	}
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(key); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return nil, err
	}
	return key, f.Close()
}

func adoptLegacyLoginsKey(dir string) error {
	current := filepath.Join(dir, DataDirKeyFile)
	legacy := filepath.Join(dir, legacyLoginsKeyFile)
	if _, err := os.Stat(current); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := readSecretKey(legacy); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return os.Rename(legacy, current)
}

func loadSecrets(ctx context.Context, db *sql.DB, dir, keyFile string) (*Secrets, error) {
	if err := adoptLegacyLoginsKey(dir); err != nil {
		return nil, fmt.Errorf("secret key: %w", err)
	}
	dataPath := filepath.Join(dir, DataDirKeyFile)
	dataKey, err := readSecretKey(dataPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("secret key: %w", err)
	}
	ids, err := sealedKeyIDs(ctx, db)
	if err != nil {
		return nil, err
	}
	var primary []byte
	var retired [][]byte
	switch {
	case keyFile != "":
		primary, err = readSecretKey(keyFile)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s is set to %s, which does not exist: create it with `openssl rand -hex 32 > %s` (or copy %s there to keep using the current key)", SecretKeyFileEnv, keyFile, keyFile, dataPath)
		}
		if err != nil {
			return nil, err
		}
		if dataKey != nil {
			retired = append(retired, dataKey)
		}
	case dataKey != nil:
		primary = dataKey
	default:
		sealed, err := holdsSealedSecrets(ctx, db, ids)
		if err != nil {
			return nil, err
		}
		if sealed {
			return nil, fmt.Errorf("the database holds encrypted secrets but the secret key %s is missing: restore it from your backup, or set %s to the key file; ent will not create a new key while encrypted secrets exist", dataPath, SecretKeyFileEnv)
		}
		if primary, err = createSecretKey(dataPath); err != nil {
			return nil, fmt.Errorf("secret key: %w", err)
		}
	}
	secrets, err := NewSecrets(primary, retired...)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, ok := secrets.key(id); !ok {
			where := dataPath
			if keyFile != "" {
				where = keyFile + " (" + SecretKeyFileEnv + ")"
			}
			return nil, fmt.Errorf("secrets in the database were encrypted with secret key %s, but the key in %s is %s: point %s at the right key file or restore it from your backup; ent will not start with the wrong key", id, where, secrets.primary.id, SecretKeyFileEnv)
		}
	}
	return secrets, nil
}

var sealedColumns = []struct{ table, column string }{
	{"settings", "value"},
	{"env_vars", "value"},
	{"user_env_vars", "value"},
	{"sandboxes", "env"},
}

func sealedKeyIDs(ctx context.Context, db *sql.DB) ([]string, error) {
	var ids []string
	for _, c := range sealedColumns {
		rows, err := db.QueryContext(ctx, `SELECT `+c.column+` FROM `+c.table+` WHERE `+c.column+` LIKE ?`, sealedPrefix+"%")
		if err != nil {
			return nil, fmt.Errorf("scan %s for encrypted values: %w", c.table, err)
		}
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				rows.Close()
				return nil, err
			}
			if id, _, ok := sealedKeyID(value); ok && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func holdsSealedSecrets(ctx context.Context, db *sql.DB, ids []string) (bool, error) {
	if len(ids) > 0 {
		return true, nil
	}
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key LIKE 'user/%/logins' AND value LIKE '%"sealed":"_%'`).Scan(&n)
	return n > 0, err
}

func (s *Store) Secrets() *Secrets {
	return s.secrets
}

func (s *Store) sealSetting(key, value string) (string, error) {
	switch SettingClassOf(key) {
	case SettingSecret:
		return s.secrets.SealString(value), nil
	case SettingUnclassified:
		if LooksSecret(key) {
			return "", fmt.Errorf("setting %q looks like it holds a secret: classify it in store.settingClasses as secret or plain before storing it", key)
		}
	}
	return value, nil
}

func (s *Store) encryptStoredSecrets(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.resealRows(ctx, tx, `SELECT key, value FROM settings`, `UPDATE settings SET value = ? WHERE key = ?`, func(key, value string) bool {
		return SettingClassOf(key) == SettingSecret || IsSealed(value)
	}); err != nil {
		return fmt.Errorf("encrypt settings: %w", err)
	}
	if err := s.resealRows(ctx, tx, `SELECT key, value FROM env_vars`, `UPDATE env_vars SET value = ? WHERE key = ?`, always); err != nil {
		return fmt.Errorf("encrypt env vars: %w", err)
	}
	if err := s.resealRows(ctx, tx, `SELECT user_id || char(0) || key, value FROM user_env_vars`, `UPDATE user_env_vars SET value = ? WHERE user_id || char(0) || key = ?`, always); err != nil {
		return fmt.Errorf("encrypt user env vars: %w", err)
	}
	if err := s.resealRows(ctx, tx, `SELECT id, env FROM sandboxes`, `UPDATE sandboxes SET env = ? WHERE id = ?`, func(_, env string) bool {
		return !emptyEnvJSON(env)
	}); err != nil {
		return fmt.Errorf("encrypt sandbox env: %w", err)
	}
	if err := s.resealRows(ctx, tx, `SELECT sandbox_id || char(0) || port, secret FROM ports`, `UPDATE ports SET secret = ? WHERE sandbox_id || char(0) || port = ?`, func(_, secret string) bool {
		return secret != ""
	}); err != nil {
		return fmt.Errorf("encrypt port secrets: %w", err)
	}
	if err := s.resealRows(ctx, tx, `SELECT id, signing_secret FROM routine_triggers`, `UPDATE routine_triggers SET signing_secret = ? WHERE id = ?`, func(_, secret string) bool {
		return secret != ""
	}); err != nil {
		return fmt.Errorf("encrypt webhook signing secrets: %w", err)
	}
	return tx.Commit()
}

func always(string, string) bool { return true }

func emptyEnvJSON(v string) bool {
	return v == "" || v == "{}" || v == "null"
}

func (s *Store) resealRows(ctx context.Context, tx *sql.Tx, query, update string, secret func(id, value string) bool) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	type change struct{ id, value string }
	var changes []change
	for rows.Next() {
		var id, value string
		if err := rows.Scan(&id, &value); err != nil {
			rows.Close()
			return err
		}
		if !secret(id, value) || s.secrets.sealedWithPrimary(value) {
			continue
		}
		plain, err := s.secrets.OpenString(value)
		if err != nil {
			rows.Close()
			return err
		}
		changes = append(changes, change{id, s.secrets.SealString(plain)})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range changes {
		if _, err := tx.ExecContext(ctx, update, c.value, c.id); err != nil {
			return err
		}
	}
	return nil
}
