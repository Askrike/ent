package server

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type fakeBrowser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newFakeBrowser(t *testing.T) fakeBrowser {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	return fakeBrowser{key: key, auth: auth}
}

func (b fakeBrowser) target(endpoint string) pushTarget {
	return pushTarget{Endpoint: endpoint, P256dh: b64(b.key.PublicKey().Bytes()), Auth: b64(b.auth)}
}

func (b fakeBrowser) open(t *testing.T, body []byte) []byte {
	t.Helper()
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != pushRecordLen || idlen != 65 {
		t.Fatalf("header rs=%d idlen=%d", rs, idlen)
	}
	asPublic, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		t.Fatal(err)
	}
	shared, err := b.key.ECDH(asPublic)
	if err != nil {
		t.Fatal(err)
	}
	info := append(append([]byte("WebPush: info\x00"), b.key.PublicKey().Bytes()...), asPublic.Bytes()...)
	ikm, _ := hkdf.Key(sha256.New, shared, b.auth, string(info), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatal("missing last-record delimiter")
	}
	return plain[:len(plain)-1]
}

func TestPushPayloadDecryptsInTheBrowser(t *testing.T) {
	browser := newFakeBrowser(t)
	body, err := encryptPush(browser.target("https://push.example/x"), []byte(`{"title":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(browser.open(t, body)); got != `{"title":"hi"}` {
		t.Fatalf("got %q", got)
	}
}

func TestVAPIDTokenIsSignedForThePushOrigin(t *testing.T) {
	keys, err := newVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	token, err := vapidJWT(keys, "https://fcm.googleapis.com/fcm/send/abc", "https://ent.example.com", time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	claims, _ := unb64(parts[1])
	var c struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	json.Unmarshal(claims, &c)
	if c.Aud != "https://fcm.googleapis.com" || c.Exp != 1000+12*3600 || c.Sub != "https://ent.example.com" {
		t.Fatalf("claims %+v", c)
	}
	pub, _ := unb64(keys.Public)
	x, y := new(big.Int).SetBytes(pub[1:33]), new(big.Int).SetBytes(pub[33:])
	sig, _ := unb64(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(&ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify with the public key browsers subscribe with")
	}
}

func TestPushTransitions(t *testing.T) {
	for _, c := range []struct {
		before, now, want string
	}{
		{"busy", "waiting", "needs you"},
		{"busy", "idle", "finished"},
		{"idle", "busy", ""},
		{"waiting", "idle", ""},
		{"", "waiting", ""},
		{"busy", "busy", ""},
	} {
		got, _ := pushTransition(c.before, c.now)
		if got != c.want {
			t.Errorf("%s -> %s: got %q want %q", c.before, c.now, got, c.want)
		}
	}
}

func TestParseLiveStatuses(t *testing.T) {
	out := `{"pid":1,"sessionId":"d6a6c74a-d4da-43ea-9a2e-d181a7994429","status":"busy","tmux":"bat-d6a6c74a:@35.%35"} attached
{"pid":2,"sessionId":"bf617cb3-2e18-4f71-a488-cc9b511c4b5b","status":"waiting","waitingFor":"permission to run Bash"}
{"pid":3,"sessionId":"../../etc","status":"idle"}
`
	got := parseLiveStatuses(out)
	if len(got) != 2 || !got[0].attached || got[1].attached || got[1].WaitingFor != "permission to run Bash" {
		t.Fatalf("%+v", got)
	}
}

func TestPushBody(t *testing.T) {
	if got := pushBody("finished", "box", "  line one\n\nline   two "); got != "Claude finished · box\nline one line two" {
		t.Fatalf("got %q", got)
	}
	if got := pushBody("needs you", "box", strings.Repeat("é", 500)); len([]rune(got)) > len("Claude needs you · box\n")+pushBodyLimit {
		t.Fatalf("not truncated: %d", len([]rune(got)))
	}
}

func TestDeliverDropsGoneSubscriptions(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	owner := addUser(t, s, "owner", false)
	browser := newFakeBrowser(t)
	var received []byte
	var auth string
	status := http.StatusCreated
	push := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, _ = io.ReadAll(r.Body)
		auth = r.Header.Get("Authorization")
		w.WriteHeader(status)
	}))
	defer push.Close()
	saved := pushHTTP
	pushHTTP = push.Client()
	defer func() { pushHTTP = saved }()

	target := browser.target(push.URL + "/sub")
	sub := store.PushSubscription{Endpoint: target.Endpoint, UserID: owner.ID, P256dh: target.P256dh, Auth: target.Auth}
	s.store.SavePushSubscription(ctx, sub)
	if err := s.deliver(ctx, sub, pushMessage{Title: "t", Body: "b", URL: "/sessions"}); err != nil {
		t.Fatal(err)
	}
	var msg pushMessage
	json.Unmarshal(browser.open(t, received), &msg)
	if msg.Title != "t" || !strings.HasPrefix(auth, "vapid t=") {
		t.Fatalf("msg %+v auth %q", msg, auth)
	}

	status = http.StatusGone
	s.deliver(ctx, sub, pushMessage{Title: "t"})
	if subs, _ := s.store.PushSubscriptions(ctx); len(subs) != 0 {
		t.Fatalf("gone subscription kept: %v", subs)
	}
}

func TestPushSubscriptionsBelongToTheirUser(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	owner := addUser(t, s, "owner", false)
	other := addUser(t, s, "other", false)
	browser := newFakeBrowser(t)
	target := browser.target("https://push.example/owner")
	s.store.SavePushSubscription(ctx, store.PushSubscription{Endpoint: target.Endpoint, UserID: owner.ID, P256dh: target.P256dh, Auth: target.Auth})
	req := httptest.NewRequest("DELETE", "/api/v1/push/subscriptions", strings.NewReader(`{"endpoint":"https://push.example/owner"}`))
	req.Header.Set("Authorization", "Bearer "+userToken(t, s, other))
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if subs, _ := s.store.PushSubscriptions(ctx); len(subs) != 1 {
		t.Fatal("another user removed the owner's subscription")
	}
	req = httptest.NewRequest("POST", "/api/v1/push/subscriptions", strings.NewReader(`{"endpoint":"http://insecure.example/x","keys":{"p256dh":"`+target.P256dh+`","auth":"`+target.Auth+`"}}`))
	req.Header.Set("Authorization", "Bearer "+userToken(t, s, other))
	res = httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("http endpoint accepted: %d", res.Code)
	}
}

func TestOnlyBrowserPushServicesAreAccepted(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":            true,
		"https://updates.push.services.mozilla.com/wpush/v2": true,
		"https://web.push.apple.com/QH":                      true,
		"https://wns2-db5p.notify.windows.com/w/?token=x":    true,
		"http://fcm.googleapis.com/fcm/send/abc":             false,
		"https://fcm.googleapis.com:8443/x":                  false,
		"https://evilfcm.googleapis.com.attacker.example/x":  false,
		"https://10.77.0.1/v1/github-token":                  false,
	} {
		if got := knownPushService(endpoint); got != want {
			t.Errorf("%s: got %v", endpoint, got)
		}
	}
}

func TestPromptSummaryNamesTheOpenDialog(t *testing.T) {
	for file, want := range map[string]string{
		"testdata/prompt-autocompact.txt": "Autocompact now defaults to 400k tokens",
		"testdata/prompt-question.txt":    "What is your favourite colour?",
	} {
		pane, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got := promptSummary(parsePrompt(string(pane))); got != want {
			t.Errorf("%s: summary %q, want %q", file, got, want)
		}
	}
	if got := promptSummary(parsePrompt("")); got != "" {
		t.Errorf("an empty screen summarized as %q", got)
	}
	asked := api.SessionPrompt{Title: "Ask · Drink", Question: "Do you prefer tea or coffee?"}
	if got := promptSummary(asked); got != "Do you prefer tea or coffee?" {
		t.Errorf("a question's tab strip summarized as %q", got)
	}
}
