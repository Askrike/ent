package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/coder/websocket"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/tunnel"
)

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	conn, err := s.hub.DialSandbox(r.Context(), rec.ID)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		conn.Close()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer context.AfterFunc(r.Context(), cancel)()
	tunnel.Pipe(s.activity.touchOnInput(rec.ID, activityTerminal, tunnel.WSConn(ctx, ws), anyBytes), conn)
}

type terminalControl struct {
	Type string `json:"type"`
	Rows int    `json:"rows"`
	Cols int    `json:"cols"`
}

func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	conn, err := s.hub.DialSandbox(r.Context(), rec.ID)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	defer conn.Close()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	s.activity.touch(rec.ID, activityTerminal)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer context.AfterFunc(r.Context(), cancel)()
	closeCode, closeReason := websocket.StatusNormalClosure, ""
	defer func() { ws.Close(closeCode, closeReason) }()
	stop := context.AfterFunc(ctx, func() { abandon(conn) })
	defer stop()

	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	if rows <= 0 {
		rows = 30
	}
	if cols <= 0 {
		cols = 100
	}
	ex := agentproto.Exec{TTY: true, Rows: rows, Cols: cols, Term: "xterm-256color", Cwd: "/home/user"}
	reattach := false
	if cmd := r.URL.Query().Get("cmd"); cmd != "" {
		ex.Shell = cmd
	} else {
		ex.Shell = webTerminalScript(webTerminalSession(principalFrom(r.Context()).user.ID), r.URL.Query().Get("fresh") == "1")
		reattach = true
		markReattachable(conn)
	}
	ac, _, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpExec, Exec: &ex, Reattach: reattach})
	if err != nil {
		ws.Write(ctx, websocket.MessageText, mustJSON(map[string]string{"type": "error", "error": err.Error()}))
		return
	}
	fw := agentproto.NewFrameWriter(conn)
	go func() {
		defer cancel()
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			s.activity.touch(rec.ID, activityTerminal)
			if typ == websocket.MessageBinary {
				if fw.Write(agentproto.FrameStdin, data) != nil {
					return
				}
				continue
			}
			var ctl terminalControl
			if json.Unmarshal(data, &ctl) != nil {
				continue
			}
			if ctl.Type == "resize" {
				fw.WriteJSON(agentproto.FrameResize, agentproto.Resize{Rows: ctl.Rows, Cols: ctl.Cols})
			}
		}
	}()
	for {
		t, payload, err := agentproto.ReadFrame(ac)
		if err != nil {
			if ctx.Err() == nil {
				closeCode, closeReason = websocket.StatusServiceRestart, "sandbox stream ended"
			}
			return
		}
		switch t {
		case agentproto.FrameStdout, agentproto.FrameStderr:
			if ws.Write(ctx, websocket.MessageBinary, payload) != nil {
				return
			}
		case agentproto.FrameExit:
			var st agentproto.ExitStatus
			json.Unmarshal(payload, &st)
			ws.Write(ctx, websocket.MessageText, mustJSON(map[string]any{"type": "exit", "code": st.Code}))
			return
		}
	}
}

func (s *Server) handleVNC(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	ac, err := s.hub.DialAgent(r.Context(), rec.ID, agentproto.Request{Op: agentproto.OpTCP, Port: 5901, Reattach: true})
	if err != nil {
		writeError(w, http.StatusConflict, "desktop unavailable: "+err.Error())
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"binary"}})
	if err != nil {
		ac.Close()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer context.AfterFunc(r.Context(), cancel)()
	client := s.activity.touchOnInput(rec.ID, activityDesktop, tunnel.WSConn(ctx, ws), notOnlyFramebufferUpdateRequests)
	if memberRight(r.Context()) == rightView {
		tunnel.Pipe(newViewOnlyRFB(client), ac)
		return
	}
	tunnel.Pipe(client, ac)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
