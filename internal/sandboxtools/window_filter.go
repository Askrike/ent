package sandboxtools

import (
	"encoding/json"
	"slices"
	"sync"
)

const proxyRequestIDBase = int64(1) << 30

type cdpEnvelope struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
}

type attachedTarget struct {
	SessionID  string `json:"sessionId"`
	TargetInfo struct {
		TargetID string `json:"targetId"`
		Type     string `json:"type"`
		OpenerID string `json:"openerId"`
	} `json:"targetInfo"`
	WaitingForDebugger bool `json:"waitingForDebugger"`
}

type heldAttach struct {
	target   attachedTarget
	messages [][]byte
}

type windowFilter struct {
	ownedMu     sync.Mutex
	owned       map[string]bool
	ownedOrder  []string
	creates     map[int64]bool
	hidden      map[string]bool
	held        []*heldAttach
	nextRequest int64
}

type filtered struct {
	toClient     [][]byte
	toChrome     [][]byte
	ownedChanged bool
}

func newWindowFilter() *windowFilter {
	return &windowFilter{owned: map[string]bool{}, creates: map[int64]bool{}, hidden: map[string]bool{}, nextRequest: proxyRequestIDBase}
}

func (f *windowFilter) ownedTargets() []string {
	f.ownedMu.Lock()
	defer f.ownedMu.Unlock()
	return slices.Clone(f.ownedOrder)
}

func (f *windowFilter) own(targetID string, out *filtered) {
	if f.owned[targetID] {
		return
	}
	f.ownedMu.Lock()
	defer f.ownedMu.Unlock()
	f.owned[targetID] = true
	f.ownedOrder = append(f.ownedOrder, targetID)
	out.ownedChanged = true
}

func (f *windowFilter) fromClient(raw []byte) filtered {
	var out filtered
	var msg cdpEnvelope
	if json.Unmarshal(raw, &msg) != nil || msg.SessionID != "" {
		out.toChrome = append(out.toChrome, raw)
		return out
	}
	switch msg.Method {
	case "Browser.close":
		reply, _ := json.Marshal(map[string]any{"id": msg.ID, "result": map[string]any{}})
		out.toClient = append(out.toClient, reply)
		return out
	case "Target.createTarget":
		params := map[string]any{}
		json.Unmarshal(msg.Params, &params)
		params["newWindow"] = true
		rewritten, _ := json.Marshal(map[string]any{"id": msg.ID, "method": msg.Method, "params": params})
		f.creates[msg.ID] = true
		out.toChrome = append(out.toChrome, rewritten)
		return out
	}
	out.toChrome = append(out.toChrome, raw)
	return out
}

func (f *windowFilter) fromChrome(raw []byte) filtered {
	var out filtered
	var msg cdpEnvelope
	if json.Unmarshal(raw, &msg) != nil {
		out.toClient = append(out.toClient, raw)
		return out
	}
	if msg.ID >= proxyRequestIDBase {
		return out
	}
	if msg.SessionID != "" {
		if f.hidden[msg.SessionID] {
			return out
		}
		if h := f.heldSession(msg.SessionID); h != nil {
			h.messages = append(h.messages, raw)
			return out
		}
		out.toClient = append(out.toClient, raw)
		return out
	}
	if msg.ID != 0 {
		if f.creates[msg.ID] {
			delete(f.creates, msg.ID)
			var created struct {
				TargetID string `json:"targetId"`
			}
			if json.Unmarshal(msg.Result, &created) == nil && created.TargetID != "" {
				f.own(created.TargetID, &out)
			}
			f.releaseHeld(&out)
		}
		out.toClient = append(out.toClient, raw)
		return out
	}
	switch msg.Method {
	case "Target.attachedToTarget":
		var a attachedTarget
		if json.Unmarshal(msg.Params, &a) != nil || a.TargetInfo.Type != "page" {
			break
		}
		if f.owned[a.TargetInfo.TargetID] || f.owned[a.TargetInfo.OpenerID] {
			f.own(a.TargetInfo.TargetID, &out)
			break
		}
		if len(f.creates) > 0 {
			f.held = append(f.held, &heldAttach{target: a, messages: [][]byte{raw}})
			return out
		}
		f.hide(a, &out)
		return out
	case "Target.detachedFromTarget":
		var d struct {
			SessionID string `json:"sessionId"`
		}
		json.Unmarshal(msg.Params, &d)
		if f.hidden[d.SessionID] {
			delete(f.hidden, d.SessionID)
			return out
		}
		if i := slices.IndexFunc(f.held, func(h *heldAttach) bool { return h.target.SessionID == d.SessionID }); i >= 0 {
			f.held = slices.Delete(f.held, i, i+1)
			return out
		}
	}
	out.toClient = append(out.toClient, raw)
	return out
}

func (f *windowFilter) heldSession(sessionID string) *heldAttach {
	for _, h := range f.held {
		if h.target.SessionID == sessionID {
			return h
		}
	}
	return nil
}

func (f *windowFilter) releaseHeld(out *filtered) {
	var still []*heldAttach
	for _, h := range f.held {
		info := h.target.TargetInfo
		switch {
		case f.owned[info.TargetID] || f.owned[info.OpenerID]:
			f.own(info.TargetID, out)
			out.toClient = append(out.toClient, h.messages...)
		case len(f.creates) > 0:
			still = append(still, h)
		default:
			f.hide(h.target, out)
		}
	}
	f.held = still
}

func (f *windowFilter) hide(a attachedTarget, out *filtered) {
	f.hidden[a.SessionID] = true
	if a.WaitingForDebugger {
		out.toChrome = append(out.toChrome, f.request("Runtime.runIfWaitingForDebugger", a.SessionID, nil))
	}
	out.toChrome = append(out.toChrome, f.request("Target.detachFromTarget", "", map[string]any{"sessionId": a.SessionID}))
}

func (f *windowFilter) request(method, sessionID string, params any) []byte {
	f.nextRequest++
	msg := cdpEnvelope{ID: f.nextRequest, Method: method, SessionID: sessionID}
	if params != nil {
		msg.Params, _ = json.Marshal(params)
	}
	b, _ := json.Marshal(msg)
	return b
}
