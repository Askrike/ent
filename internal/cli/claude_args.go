package cli

import "strings"

type claudeMode int

const (
	claudeNew claudeMode = iota
	claudeDirect
	claudePrint
	claudeHelp
	claudeContinue
	claudeResume
)

type claudeRequest struct {
	mode       claudeMode
	args       []string
	resumeID   string
	sessionID  string
	fork       bool
	background bool
	subagents  string
}

var claudeSubcommands = map[string]bool{
	"accept-program": true, "agents": true, "attach": true, "auth": true, "auto-mode": true,
	"doctor": true, "gateway": true, "import": true, "install": true, "logs": true,
	"mcp": true, "plugin": true, "plugins": true, "purge": true, "respawn": true,
	"rm": true, "setup-token": true, "stop": true, "kill": true, "ultrareview": true,
	"update": true, "upgrade": true,
}

func parseClaudeArgs(argv []string) claudeRequest {
	subagents, rest := takeSubagentModel(argv)
	req := parseClaudeRequest(rest)
	req.subagents = subagents
	return req
}

func takeSubagentModel(argv []string) (string, []string) {
	var model string
	rest := make([]string, 0, len(argv))
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--subagent-model" && i+1 < len(argv):
			model = argv[i+1]
			i++
		case strings.HasPrefix(a, "--subagent-model="):
			model = strings.TrimPrefix(a, "--subagent-model=")
		default:
			rest = append(rest, a)
		}
	}
	return model, rest
}

func parseClaudeRequest(argv []string) claudeRequest {
	if len(argv) > 0 && claudeSubcommands[argv[0]] {
		return claudeRequest{mode: claudeDirect, args: argv}
	}
	for _, a := range argv {
		switch a {
		case "-h", "--help":
			return claudeRequest{mode: claudeHelp}
		case "-v", "--version":
			return claudeRequest{mode: claudeDirect, args: argv}
		case "-p", "--print":
			return claudeRequest{mode: claudePrint, args: argv}
		}
	}
	req := claudeRequest{mode: claudeNew}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		hasValue := i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-")
		switch {
		case a == "-c" || a == "--continue":
			req.mode = claudeContinue
		case a == "-r" || a == "--resume":
			req.mode = claudeResume
			if hasValue {
				req.resumeID = argv[i+1]
				i++
			}
		case strings.HasPrefix(a, "--resume="):
			req.mode = claudeResume
			req.resumeID = strings.TrimPrefix(a, "--resume=")
		case a == "--session-id" && hasValue:
			req.sessionID = argv[i+1]
			i++
		case strings.HasPrefix(a, "--session-id="):
			req.sessionID = strings.TrimPrefix(a, "--session-id=")
		case a == "--fork-session":
			req.fork = true
		case a == "--bg" || a == "--background":
			req.background = true
		default:
			req.args = append(req.args, a)
		}
	}
	return req
}

func hasClaudeFlag(args []string, names ...string) bool {
	for _, a := range args {
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") {
				return true
			}
		}
	}
	return false
}
