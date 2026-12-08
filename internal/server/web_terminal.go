package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

const (
	webTerminalSocket       = "bat-web"
	webTerminalHistory      = 50000
	webTerminalCaptureLines = 5000
)

func webTerminalSession(userID string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return '-'
	}, userID)
	if safe == "" {
		return "web"
	}
	return "web-" + safe
}

func webTerminalScript(session string, fresh bool) string {
	tmux := "tmux -L " + webTerminalSocket
	var script strings.Builder
	if fresh {
		fmt.Fprintf(&script, "%s kill-session -t %s >/dev/null 2>&1\n", tmux, shellQuote("="+session))
	}
	fmt.Fprintf(&script, "exec %s start-server \\; set-option -s escape-time 10 \\; set-option -g history-limit %d \\; set-option -g mouse on \\; set-option -g status off \\; set-option -g prefix None \\; new-session -A -s %s",
		tmux, webTerminalHistory, shellQuote(session))
	return script.String()
}

func webTerminalCaptureScript(session string) string {
	return fmt.Sprintf("tmux -L %s capture-pane -p -J -S -%d -t %s 2>/dev/null || true",
		webTerminalSocket, webTerminalCaptureLines, shellQuote("="+session+":"))
}

func trimTerminalText(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

func (s *Server) handleTerminalText(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	conn, err := s.hub.DialSandbox(ctx, rec.ID)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var stdout, stderr limitedBuffer
	stdout.limit, stderr.limit = 4<<20, 64<<10
	session := webTerminalSession(principalFrom(r.Context()).user.ID)
	if _, err := agentproto.RunExec(conn, agentproto.Exec{Shell: webTerminalCaptureScript(session), Cwd: "/home/user"}, agentproto.ExecIO{Stdout: &stdout, Stderr: &stderr}); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": trimTerminalText(stdout.String())})
}
