package server

import (
	"fmt"
	"strings"
)

const (
	webTerminalSocket  = "bat-web"
	webTerminalHistory = 50000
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
