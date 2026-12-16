package serverupdate

import "strings"

func unitSettings(unit string) (channel, from, publicKey string) {
	for _, line := range strings.Split(unit, "\n") {
		rest, ok := strings.CutPrefix(line, "ExecStart=")
		if !ok {
			continue
		}
		args := unquoteArgs(rest)
		for i := 0; i < len(args); i++ {
			name, value, inline := strings.Cut(args[i], "=")
			if !inline && i+1 < len(args) {
				value = args[i+1]
			}
			switch name {
			case "--channel":
				channel = value
			case "--from":
				from = value
			case "--public-key":
				publicKey = value
			default:
				continue
			}
			if !inline {
				i++
			}
		}
	}
	return channel, from, publicKey
}

func unquoteArgs(s string) []string {
	var args []string
	var cur strings.Builder
	quoted, escaped, have := false, false, false
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
			have = true
		case (r == ' ' || r == '\t') && !quoted:
			if have || cur.Len() > 0 {
				args = append(args, strings.ReplaceAll(strings.ReplaceAll(cur.String(), "$$", "$"), "%%", "%"))
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if have || cur.Len() > 0 {
		args = append(args, strings.ReplaceAll(strings.ReplaceAll(cur.String(), "$$", "$"), "%%", "%"))
	}
	return args
}
