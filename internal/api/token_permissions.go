package api

import (
	"slices"
	"strings"
)

const (
	PermSandboxesRead  = "sandboxes:read"
	PermSandboxesWrite = "sandboxes:write"
	PermSandboxesExec  = "sandboxes:exec"
	PermSessionsRead   = "sessions:read"
	PermSessionsWrite  = "sessions:write"
	PermPortsWrite     = "ports:write"
	PermTemplatesRead  = "templates:read"
	PermTemplatesWrite = "templates:write"
	PermRoutinesRead   = "routines:read"
	PermRoutinesWrite  = "routines:write"
)

type TokenPermission struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

var TokenPermissions = []TokenPermission{
	{PermSandboxesRead, "list sandboxes and see their state, stats and listening ports"},
	{PermSandboxesWrite, "create, start, stop, restart, rename, fork, move and delete sandboxes"},
	{PermSandboxesExec, "run commands, open terminals, SSH and the desktop, and copy files in and out"},
	{PermSessionsRead, "list Claude sessions and read their messages"},
	{PermSessionsWrite, "start, message, interrupt, stop, archive and share Claude sessions"},
	{PermPortsWrite, "share and unshare ports"},
	{PermTemplatesRead, "list templates"},
	{PermTemplatesWrite, "save and delete templates"},
	{PermRoutinesRead, "list routines and read their runs"},
	{PermRoutinesWrite, "create, change, run and delete routines"},
}

func ReadPermissions() []string {
	return []string{PermSandboxesRead, PermSessionsRead, PermTemplatesRead, PermRoutinesRead}
}

func KnownTokenPermission(name string) bool {
	return slices.ContainsFunc(TokenPermissions, func(p TokenPermission) bool { return p.Name == name })
}

func ImpliedPermissions(granted []string) map[string]bool {
	out := map[string]bool{}
	for _, name := range granted {
		out[name] = true
		resource, level, _ := strings.Cut(name, ":")
		if level == "write" {
			out[resource+":read"] = true
		}
		switch resource {
		case "sandboxes", "sessions", "ports":
			out[PermSandboxesRead] = true
		}
	}
	return out
}

func CanonicalPermissions(names []string) []string {
	var out []string
	for _, p := range TokenPermissions {
		if slices.Contains(names, p.Name) {
			out = append(out, p.Name)
		}
	}
	return out
}
