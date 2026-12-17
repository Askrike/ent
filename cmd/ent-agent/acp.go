package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/Askrike/ent/internal/acp"
)

const (
	acpExitNotRunning    = 3
	acpExitFolderMissing = 5
	acpExitRunning       = 6
)

func acpCommand(args []string) {
	paths := acp.DefaultPaths()
	if len(args) == 0 {
		acpUsage()
	}
	switch args[0] {
	case "start":
		acpStart(paths, args[1:])
	case "run":
		if len(args) != 2 {
			acpUsage()
		}
		if err := paths.RunSupervisor(args[1]); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent acp run:", err)
			os.Exit(1)
		}
	case "stop":
		forget := len(args) > 1 && args[1] == "--forget"
		if forget {
			args = args[1:]
		}
		sid := acpSessionArg(args)
		paths.Stop(sid, forget)
	case "status":
		sid := acpSessionArg(args)
		st, live := paths.Live(sid)
		if !live {
			st.Status = acp.StatusStopped
		}
		json.NewEncoder(os.Stdout).Encode(st)
		if !live {
			os.Exit(acpExitNotRunning)
		}
	case "prompt":
		sid := acpSessionArg(args)
		st, _ := paths.Live(sid)
		json.NewEncoder(os.Stdout).Encode(acp.SessionPromptFor(st))
	case "keys":
		if len(args) < 3 {
			acpUsage()
		}
		acpExit("keys", paths.PressKeys(acpSessionArg(args[:2]), args[2:]))
	case "cancel":
		sid := acpSessionArg(args)
		_, err := paths.Send(sid, acp.Command{Op: "cancel"}, 5*time.Second)
		acpExit("cancel", err)
	default:
		acpUsage()
	}
}

func acpStart(paths acp.Paths, args []string) {
	wait := 150 * time.Second
	if len(args) == 2 && args[0] == "--wait" {
		if seconds, err := strconv.Atoi(args[1]); err == nil && seconds > 0 {
			wait = time.Duration(seconds) * time.Second
		}
	}
	var req acp.StartRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		fmt.Fprintln(os.Stderr, "ent-agent acp start: invalid request:", err)
		os.Exit(2)
	}
	sid, err := paths.Start(req, wait)
	switch {
	case errors.Is(err, acp.ErrFolderMissing):
		fmt.Fprintln(os.Stderr, "ent-agent acp start:", err)
		os.Exit(acpExitFolderMissing)
	case errors.Is(err, acp.ErrRunning):
		fmt.Fprintln(os.Stderr, "ent-agent acp start:", err)
		os.Exit(acpExitRunning)
	case err != nil:
		fmt.Fprintln(os.Stderr, "ent-agent acp start:", err)
		os.Exit(1)
	}
	json.NewEncoder(os.Stdout).Encode(map[string]string{"sessionId": sid})
}

func acpSessionArg(args []string) string {
	if len(args) != 2 || !acp.ValidSessionID(args[1]) {
		acpUsage()
	}
	return args[1]
}

func acpExit(op string, err error) {
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "ent-agent acp "+op+":", err)
	if errors.Is(err, acp.ErrNotRunning) {
		os.Exit(acpExitNotRunning)
	}
	os.Exit(1)
}

func acpUsage() {
	fmt.Fprintln(os.Stderr, "usage: ent-agent acp start [--wait seconds] < request.json | run <request> | stop [--forget] <session> | status <session> | prompt <session> | keys <session> <key>... | cancel <session>")
	os.Exit(2)
}
