package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func rawDB(t *testing.T, dir string) *DB {
	t.Helper()
	url, err := ConfiguredDatabaseURL(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(t.Context(), dir, url)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func rawValue(t *testing.T, dir, query string, args ...any) string {
	t.Helper()
	db := rawDB(t, dir)
	defer db.Close()
	var v string
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func rawExec(t *testing.T, dir string, statements ...string) {
	t.Helper()
	db := rawDB(t, dir)
	defer db.Close()
	for _, stmt := range statements {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func openDir(t *testing.T, dir, keyFile string) *Store {
	t.Helper()
	s, err := OpenWithSecretKey(dir, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func writeKey(t *testing.T, path string) []byte {
	t.Helper()
	key := make([]byte, secretKeySize)
	rand.Read(key)
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestSecretSettingsAreEncryptedAtRestAndPlainOnesAreNot(t *testing.T) {
	dir := t.TempDir()
	s := openDir(t, dir, "")
	ctx := t.Context()
	if err := s.SetSettingJSON(ctx, UserSettingKey("u1", "github_pat"), map[string]string{"token": "ghp_supersecret"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, "secret", "hmac-value"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, UserSettingKey("u1", "git"), `{"name":"Ada"}`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	for key, plain := range map[string]string{UserSettingKey("u1", "github_pat"): "ghp_supersecret", "secret": "hmac-value"} {
		raw := rawValue(t, dir, `SELECT value FROM settings WHERE key = ?`, key)
		if !IsSealed(raw) || strings.Contains(raw, plain) {
			t.Fatalf("%s is stored as %q", key, raw)
		}
	}
	if raw := rawValue(t, dir, `SELECT value FROM settings WHERE key = ?`, UserSettingKey("u1", "git")); raw != `{"name":"Ada"}` {
		t.Fatalf("plain setting stored as %q", raw)
	}
	info, err := os.Stat(filepath.Join(dir, DataDirKeyFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", info, err)
	}

	s = openDir(t, dir, "")
	defer s.Close()
	var pat map[string]string
	if found, err := s.SettingJSON(ctx, UserSettingKey("u1", "github_pat"), &pat); err != nil || !found || pat["token"] != "ghp_supersecret" {
		t.Fatalf("read back %v %v %v", pat, found, err)
	}
}

func TestEnvVarsAndSandboxEnvAreEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	s := openDir(t, dir, "")
	ctx := t.Context()
	if err := s.SetEnvVar(ctx, "u1", "OPENAI_API_KEY", "sk-live-123", true); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSandbox(ctx, SandboxRecord{Sandbox: api.Sandbox{ID: "sb1", Name: "box", State: api.SandboxCreating, CreatedAt: time.Now()}, Env: map[string]string{"TOKEN": "abc-secret"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSandbox(ctx, SandboxRecord{Sandbox: api.Sandbox{ID: "sb2", Name: "bare", State: api.SandboxCreating, CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	vars, err := s.EnvVars(ctx, "u1")
	if err != nil || len(vars) != 1 || vars[0].Value != "sk-live-123" || !vars[0].Secret {
		t.Fatalf("env vars %v %v", vars, err)
	}
	box, err := s.Sandbox(ctx, "box")
	if err != nil || box.Env["TOKEN"] != "abc-secret" {
		t.Fatalf("sandbox env %v %v", box.Env, err)
	}
	s.Close()
	if raw := rawValue(t, dir, `SELECT value FROM user_env_vars WHERE key = 'OPENAI_API_KEY'`); !IsSealed(raw) || strings.Contains(raw, "sk-live") {
		t.Fatalf("env var stored as %q", raw)
	}
	if raw := rawValue(t, dir, `SELECT env FROM sandboxes WHERE id = 'sb1'`); !IsSealed(raw) || strings.Contains(raw, "abc-secret") {
		t.Fatalf("sandbox env stored as %q", raw)
	}
	if raw := rawValue(t, dir, `SELECT env FROM sandboxes WHERE id = 'sb2'`); raw != "{}" {
		t.Fatalf("empty sandbox env stored as %q", raw)
	}
}

func plaintextFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s := openDir(t, dir, "")
	s.Close()
	os.Remove(filepath.Join(dir, DataDirKeyFile))
	rawExec(t, dir,
		`INSERT INTO settings (key, value) VALUES ('secret', 'aabbcc')`,
		`INSERT INTO settings (key, value) VALUES ('github', '{"pem":"-----BEGIN RSA PRIVATE KEY-----","clientSecret":"cs"}')`,
		`INSERT INTO settings (key, value) VALUES ('user/u1/claude_accounts', '{"accounts":[{"token":"sk-ant-oat01-x"}]}')`,
		`INSERT INTO settings (key, value) VALUES ('user/u1/github_user', '{"token":"ghu_x"}')`,
		`INSERT INTO settings (key, value) VALUES ('user/u1/git', '{"name":"Ada"}')`,
		`INSERT INTO settings (key, value) VALUES ('sandbox-previous-name:old', 'sb1')`,
		`INSERT INTO env_vars (key, value, secret) VALUES ('LEGACY', 'legacy-value', 1)`,
		`INSERT INTO user_env_vars (user_id, key, value, secret) VALUES ('u1', 'API_KEY', 'plain-api-key', 1)`,
		`INSERT INTO sandboxes (id, name, node_id, state, size, cpus, memory_mb, disk_gb, env, created_at, updated_at) VALUES ('sb1', 'box', '', 'stopped', 'small', 1, 1024, 10, '{"TOKEN":"env-secret"}', 0, 0)`,
	)
	return dir
}

func TestPlaintextSecretsAreEncryptedOnStartupOnce(t *testing.T) {
	dir := plaintextFixture(t)
	legacyKey := make([]byte, secretKeySize)
	rand.Read(legacyKey)
	if err := os.WriteFile(filepath.Join(dir, legacyLoginsKeyFile), legacyKey, 0o600); err != nil {
		t.Fatal(err)
	}

	s := openDir(t, dir, "")
	ctx := t.Context()
	if _, err := os.Stat(filepath.Join(dir, legacyLoginsKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("logins.key should have become %s: %v", DataDirKeyFile, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, DataDirKeyFile)); !bytes.Equal(got, legacyKey) {
		t.Fatal("the existing logins key must be kept as the secret key")
	}
	if v, err := s.Setting(ctx, "secret"); err != nil || v != "aabbcc" {
		t.Fatalf("secret %q %v", v, err)
	}
	var app map[string]string
	if _, err := s.SettingJSON(ctx, "github", &app); err != nil || app["clientSecret"] != "cs" {
		t.Fatalf("github app %v %v", app, err)
	}
	vars, err := s.EnvVars(ctx, "u1")
	if err != nil || len(vars) != 1 || vars[0].Value != "plain-api-key" {
		t.Fatalf("env vars %v %v", vars, err)
	}
	box, err := s.Sandbox(ctx, "sb1")
	if err != nil || box.Env["TOKEN"] != "env-secret" {
		t.Fatalf("sandbox env %v %v", box.Env, err)
	}
	s.Close()

	snapshot := map[string]string{}
	for _, q := range []string{
		`SELECT value FROM settings WHERE key = 'secret'`,
		`SELECT value FROM settings WHERE key = 'github'`,
		`SELECT value FROM settings WHERE key = 'user/u1/claude_accounts'`,
		`SELECT value FROM settings WHERE key = 'user/u1/github_user'`,
		`SELECT value FROM env_vars WHERE key = 'LEGACY'`,
		`SELECT value FROM user_env_vars WHERE key = 'API_KEY'`,
		`SELECT env FROM sandboxes WHERE id = 'sb1'`,
	} {
		raw := rawValue(t, dir, q)
		if !IsSealed(raw) {
			t.Fatalf("%s left plaintext %q", q, raw)
		}
		snapshot[q] = raw
	}
	for q, want := range map[string]string{
		`SELECT value FROM settings WHERE key = 'user/u1/git'`:               `{"name":"Ada"}`,
		`SELECT value FROM settings WHERE key = 'sandbox-previous-name:old'`: "sb1",
	} {
		if raw := rawValue(t, dir, q); raw != want {
			t.Fatalf("%s changed a plain value to %q", q, raw)
		}
	}

	openDir(t, dir, "").Close()
	for q, before := range snapshot {
		if after := rawValue(t, dir, q); after != before {
			t.Fatalf("second startup re-encrypted %s", q)
		}
	}
}

func TestStartupRefusesWithoutTheKeyForEncryptedSecrets(t *testing.T) {
	dir := t.TempDir()
	s := openDir(t, dir, "")
	if err := s.SetSetting(t.Context(), "secret", "hmac"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	keyPath := filepath.Join(dir, DataDirKeyFile)
	os.Remove(keyPath)

	if _, err := OpenWithSecretKey(dir, ""); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("opened without the key: %v", err)
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatal("a new key was created while encrypted secrets exist")
	}

	other := filepath.Join(t.TempDir(), "other.key")
	writeKey(t, other)
	if _, err := OpenWithSecretKey(dir, other); err == nil || !strings.Contains(err.Error(), "wrong key") {
		t.Fatalf("opened with the wrong key: %v", err)
	}
	if _, err := OpenWithSecretKey(dir, filepath.Join(t.TempDir(), "absent.key")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("opened with a missing key file: %v", err)
	}
}

func TestStartupRefusesWhenSavedLoginsLostTheirKey(t *testing.T) {
	dir := t.TempDir()
	s := openDir(t, dir, "")
	s.Close()
	os.Remove(filepath.Join(dir, DataDirKeyFile))
	rawExec(t, dir, `INSERT INTO settings (key, value) VALUES ('user/u1/logins', '[{"id":"l1","sealed":"AAAA"}]')`)
	if _, err := OpenWithSecretKey(dir, ""); err == nil {
		t.Fatal("opened although sealed logins have no key")
	}
}

func TestMovingToAKeyFileOutsideTheDataDirReencrypts(t *testing.T) {
	dir := t.TempDir()
	s := openDir(t, dir, "")
	ctx := t.Context()
	s.SetSetting(ctx, "secret", "hmac")
	s.SetEnvVar(ctx, "u1", "K", "v", false)
	sealed := s.Secrets().Seal([]byte("login"), []byte("l1"))
	s.Close()

	outside := filepath.Join(t.TempDir(), "ent-secret-key")
	writeKey(t, outside)
	s = openDir(t, dir, outside)
	if !s.Secrets().HasRetiredKeys() {
		t.Fatal("the data-dir key should stay readable as a retired key")
	}
	if plain, current, err := s.Secrets().Open(sealed, []byte("l1")); err != nil || current || string(plain) != "login" {
		t.Fatalf("open with retired key: %q %v %v", plain, current, err)
	}
	newID := s.Secrets().PrimaryKeyID()
	s.Close()
	for _, q := range []string{`SELECT value FROM settings WHERE key = 'secret'`, `SELECT value FROM user_env_vars WHERE key = 'K'`} {
		if raw := rawValue(t, dir, q); !strings.HasPrefix(raw, sealedPrefix+newID+":") {
			t.Fatalf("%s not re-encrypted with the new key: %q", q, raw)
		}
	}

	os.Remove(filepath.Join(dir, DataDirKeyFile))
	s = openDir(t, dir, outside)
	defer s.Close()
	if v, err := s.Setting(ctx, "secret"); err != nil || v != "hmac" {
		t.Fatalf("after removing the old key: %q %v", v, err)
	}
	if _, err := os.Stat(filepath.Join(dir, DataDirKeyFile)); !os.IsNotExist(err) {
		t.Fatal("a key was written to the data dir although ENT_SECRET_KEY_FILE is set")
	}
}

func TestLoginsSealedByTheOldLoginsKeyStillOpen(t *testing.T) {
	dir := t.TempDir()
	key := make([]byte, secretKeySize)
	rand.Read(key)
	os.WriteFile(filepath.Join(dir, legacyLoginsKeyFile), key, 0o600)
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	legacy := aead.Seal(nonce, nonce, []byte(`{"password":"pw"}`), []byte("l1"))

	s := openDir(t, dir, "")
	defer s.Close()
	plain, current, err := s.Secrets().Open(legacy, []byte("l1"))
	if err != nil || !current || string(plain) != `{"password":"pw"}` {
		t.Fatalf("legacy login: %q %v %v", plain, current, err)
	}
}

func TestSecretLookingSettingsMustBeClassified(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	for _, key := range []string{"slack_token", UserSettingKey("u1", "openai_api_key"), "webhook_secret", UserSettingKey("u1", "vault_password"), "service_credentials", "signing_pem"} {
		if err := s.SetSetting(ctx, key, "x"); err == nil {
			t.Errorf("SetSetting(%q) stored an unclassified secret-looking setting", key)
		}
	}
	if err := s.SetSetting(ctx, UserSettingKey("u1", "theme"), "dark"); err != nil {
		t.Fatal(err)
	}
	for _, name := range LegacyUserSettings {
		if SettingClassOf(name) == SettingUnclassified {
			t.Errorf("legacy user setting %q is not classified", name)
		}
	}
	for name, class := range settingClasses {
		if LooksSecret(name) && class != SettingSecret {
			t.Errorf("%q looks secret but is classified plain", name)
		}
	}
}

func TestSecretKeyFormats(t *testing.T) {
	key := make([]byte, secretKeySize)
	rand.Read(key)
	hexKey := []byte(hex.EncodeToString(key) + "\n")
	b64, _ := json.Marshal(key)
	for name, data := range map[string][]byte{"raw": key, "hex": hexKey, "base64": bytes.Trim(b64, `"`)} {
		got, err := ParseSecretKey(data)
		if err != nil || !bytes.Equal(got, key) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ParseSecretKey([]byte("short")); err == nil {
		t.Error("accepted a short key")
	}
}

func TestPreviewPortSecretsAreEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	s := openDir(t, dir, "")
	ctx := t.Context()
	if err := s.SetPort(ctx, "sb1", 3000, false, "port-secret-3000"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPrivatePort(ctx, "sb1", 4000, "port-secret-4000"); err != nil {
		t.Fatal(err)
	}
	for port, want := range map[int]string{3000: "port-secret-3000", 4000: "port-secret-4000"} {
		access, err := s.PortAccess(ctx, "sb1", port)
		if err != nil || access.Secret != want {
			t.Fatalf("port %d: %q %v", port, access.Secret, err)
		}
	}
	s.Close()
	if raw := rawValue(t, dir, `SELECT secret FROM ports WHERE port = 3000`); !IsSealed(raw) || strings.Contains(raw, "port-secret") {
		t.Fatalf("port secret stored as %q", raw)
	}

	rawExec(t, dir, `INSERT INTO ports (sandbox_id, port, public, secret) VALUES ('sb1', 5000, 0, 'legacy-port-secret')`)
	s = openDir(t, dir, "")
	access, err := s.PortAccess(ctx, "sb1", 5000)
	if err != nil || access.Secret != "legacy-port-secret" {
		t.Fatalf("legacy port: %q %v", access.Secret, err)
	}
	s.Close()
	if raw := rawValue(t, dir, `SELECT secret FROM ports WHERE port = 5000`); !IsSealed(raw) {
		t.Fatalf("legacy port secret was not encrypted on startup: %q", raw)
	}
}

func TestWebhookSigningSecretsAreEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	s := openDir(t, dir, "")
	ctx := t.Context()
	s.Close()
	rawExec(t, dir,
		`INSERT INTO routines (id, user_id, name, prompt, action, timezone, created_by, created_at, updated_at) VALUES ('r1', 'u1', 'hook', 'p', 'new_session', 'UTC', 'user', 0, 0)`,
		`INSERT INTO routine_triggers (id, routine_id, kind, signing_secret) VALUES ('t1', 'r1', 'webhook', 'whs_legacy')`,
		`INSERT INTO routine_triggers (id, routine_id, kind) VALUES ('t2', 'r1', 'webhook')`,
	)
	s = openDir(t, dir, "")
	if raw := rawValue(t, dir, `SELECT signing_secret FROM routine_triggers WHERE id = 't1'`); !IsSealed(raw) || strings.Contains(raw, "whs_legacy") {
		t.Fatalf("legacy signing secret not encrypted on startup: %q", raw)
	}
	if tr, err := s.Trigger(ctx, "t1"); err != nil || tr.Signing != "whs_legacy" {
		t.Fatalf("legacy trigger: %q %v", tr.Signing, err)
	}
	if err := s.SetTriggerSigning(ctx, "t2", "whs_new"); err != nil {
		t.Fatal(err)
	}
	if raw := rawValue(t, dir, `SELECT signing_secret FROM routine_triggers WHERE id = 't2'`); !IsSealed(raw) || strings.Contains(raw, "whs_new") {
		t.Fatalf("signing secret stored as %q", raw)
	}
	triggers, err := s.RoutineTriggers(ctx, "r1")
	if err != nil || len(triggers) != 2 || triggers[1].Signing != "whs_new" {
		t.Fatalf("triggers %+v %v", triggers, err)
	}
	r, err := s.Routine(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRoutine(ctx, r, triggers); err != nil {
		t.Fatal(err)
	}
	if tr, err := s.Trigger(ctx, "t2"); err != nil || tr.Signing != "whs_new" {
		t.Fatalf("after an update the signing secret reads %q %v", tr.Signing, err)
	}
	s.Close()
}
