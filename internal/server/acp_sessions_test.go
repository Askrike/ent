package server

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestSessionListingCarriesTheEngine(t *testing.T) {
	const acpID = "11111111-2222-4333-8444-555555555555"
	const termID = "21111111-2222-4333-8444-555555555555"
	out := "\x1elive\n" +
		`{"pid":10,"sessionId":"` + acpID + `","status":"waiting","waitingFor":"permission: Write a.txt","engine":"acp"}` + "\n" +
		`{"pid":11,"sessionId":"` + termID + `","status":"busy","tmux":"ent-2111:@1.%1","kind":"interactive"}` + "\n" +
		"\x1euntouched\n" + acpID + " " + termID + "\n"
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb", Name: "box"})
	engines := map[string]string{}
	for _, s := range sessions {
		engines[s.ID] = s.Engine
		if s.ID == acpID && (!s.Waiting || s.WaitingFor != "permission: Write a.txt") {
			t.Fatalf("acp session lost its question: %+v", s)
		}
	}
	if engines[acpID] != "acp" || engines[termID] != "" {
		t.Fatalf("engines = %v", engines)
	}
}

func TestStoppingAndResumingTouchTheACPEngine(t *testing.T) {
	sid := "11111111-2222-4333-8444-555555555555"
	if !strings.HasPrefix(stopSessionScript(sid), "ent-agent acp stop "+sid+" ") {
		t.Fatalf("stop does not stop an ACP supervisor first:\n%s", stopSessionScript(sid))
	}
	if !strings.Contains(sessionResumeScript(sid, "", "", ""), "ent-agent acp stop --forget "+sid) {
		t.Fatal("resuming in the terminal must take the session off the ACP engine")
	}
}

func TestACPStartScriptPassesTheRequest(t *testing.T) {
	req := acpStartRequest{Cwd: "/home/user/app", Prompt: "it's \"quoted\"", MessageID: "m1", Model: "claude-opus-5-5"}
	script := acpStartScript(req, shellQuote(req.Cwd))
	start := strings.LastIndex(script, "printf %s '") + len("printf %s '")
	end := strings.Index(script[start:], "'")
	raw, err := base64.StdEncoding.DecodeString(script[start : start+end])
	if err != nil {
		t.Fatal(err)
	}
	var got acpStartRequest
	if err := json.Unmarshal(raw, &got); err != nil || got.Prompt != req.Prompt || got.MessageID != "m1" || got.Cwd != req.Cwd {
		t.Fatalf("decoded %+v, %v", got, err)
	}
	if !strings.Contains(script, "ent-agent acp start --wait") {
		t.Fatal("script does not start the supervisor")
	}
	if validEngine("tmux") || !validEngine("") || !validEngine("acp") || !validEngine("terminal") {
		t.Fatal("validEngine accepts the wrong names")
	}
}
