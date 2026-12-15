package sandboxtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func attachEvent(sessionID, targetID, opener string, waiting bool) []byte {
	b, _ := json.Marshal(map[string]any{"method": "Target.attachedToTarget", "params": map[string]any{
		"sessionId":          sessionID,
		"targetInfo":         map[string]any{"targetId": targetID, "type": "page", "openerId": opener},
		"waitingForDebugger": waiting,
	}})
	return b
}

func methods(messages [][]byte) []string {
	var out []string
	for _, m := range messages {
		var e cdpEnvelope
		json.Unmarshal(m, &e)
		label := e.Method
		if label == "" {
			label = fmt.Sprintf("reply %d", e.ID)
		}
		if e.SessionID != "" {
			label += "@" + e.SessionID
		}
		var a attachedTarget
		if e.Method == "Target.attachedToTarget" && json.Unmarshal(e.Params, &a) == nil {
			label += ":" + a.TargetInfo.TargetID
		}
		out = append(out, label)
	}
	return out
}

func TestWindowFilterHidesOtherSessionsWindowsAndKeepsItsOwn(t *testing.T) {
	f := newWindowFilter()
	out := f.fromChrome(attachEvent("s-other", "other-window", "", false))
	if len(out.toClient) != 0 || strings.Join(methods(out.toChrome), ",") != "Target.detachFromTarget" {
		t.Fatalf("an existing window of another session must be detached quietly, got client=%v chrome=%v", methods(out.toClient), methods(out.toChrome))
	}
	if out := f.fromChrome([]byte(`{"method":"Page.frameNavigated","sessionId":"s-other"}`)); len(out.toClient) != 0 {
		t.Fatal("events of a hidden window leaked to the client")
	}
	if out := f.fromChrome([]byte(`{"method":"Target.detachedFromTarget","params":{"sessionId":"s-other","targetId":"other-window"}}`)); len(out.toClient) != 0 {
		t.Fatal("the detach of a hidden window leaked to the client")
	}

	create := f.fromClient([]byte(`{"id":7,"method":"Target.createTarget","params":{"url":"about:blank"}}`))
	var sent struct {
		Params map[string]any `json:"params"`
	}
	json.Unmarshal(create.toChrome[0], &sent)
	if sent.Params["newWindow"] != true || sent.Params["url"] != "about:blank" {
		t.Fatalf("a new page must open in its own window: %s", create.toChrome[0])
	}

	if out := f.fromChrome(attachEvent("s-mine", "my-window", "", true)); len(out.toClient)+len(out.toChrome) != 0 {
		t.Fatal("a window that may be the one being created must wait for the create reply")
	}
	f.fromChrome([]byte(`{"method":"Runtime.executionContextCreated","sessionId":"s-mine"}`))
	f.fromChrome(attachEvent("s-race", "racing-window", "", true))
	out = f.fromChrome([]byte(`{"id":7,"result":{"targetId":"my-window"}}`))
	if got := strings.Join(methods(out.toClient), ","); got != "Target.attachedToTarget:my-window,Runtime.executionContextCreated@s-mine,reply 7" {
		t.Fatalf("the created window must reach the client before the reply, in order: %s", got)
	}
	if got := strings.Join(methods(out.toChrome), ","); got != "Runtime.runIfWaitingForDebugger@s-race,Target.detachFromTarget" {
		t.Fatalf("a window another session opened meanwhile must be resumed and detached: %s", got)
	}
	if !out.ownedChanged || strings.Join(f.ownedTargets(), ",") != "my-window" {
		t.Fatalf("owned = %v", f.ownedTargets())
	}

	out = f.fromChrome(attachEvent("s-popup", "popup", "my-window", true))
	if got := strings.Join(methods(out.toClient), ","); got != "Target.attachedToTarget:popup" {
		t.Fatalf("a popup of the session's window belongs to the session: %s", got)
	}
	if strings.Join(f.ownedTargets(), ",") != "my-window,popup" {
		t.Fatalf("owned = %v", f.ownedTargets())
	}
}

func TestWindowFilterKeepsTheSharedChromeOpen(t *testing.T) {
	f := newWindowFilter()
	out := f.fromClient([]byte(`{"id":3,"method":"Browser.close"}`))
	if len(out.toChrome) != 0 || string(out.toClient[0]) != `{"id":3,"result":{}}` {
		t.Fatalf("Browser.close must never reach the Chrome other sessions use: chrome=%s client=%s", out.toChrome, out.toClient)
	}
}

func TestWindowFilterDropsRepliesToItsOwnRequests(t *testing.T) {
	f := newWindowFilter()
	hide := f.fromChrome(attachEvent("s-other", "other", "", true))
	for _, m := range hide.toChrome {
		var e cdpEnvelope
		json.Unmarshal(m, &e)
		reply, _ := json.Marshal(map[string]any{"id": e.ID, "result": map[string]any{}, "sessionId": e.SessionID})
		if out := f.fromChrome(reply); len(out.toClient) != 0 {
			t.Fatalf("reply %s to the filter's own request reached the client", reply)
		}
	}
}

func TestBrowserToolIgnoresTheOldIsolationFlags(t *testing.T) {
	got := withoutIsolationFlags([]string{"--storage-state", "/x.json", "--caps", "vision", "--storage-state=/y.json", "--isolated"})
	if strings.Join(got, " ") != "--caps vision" {
		t.Fatalf("got %v", got)
	}
}
