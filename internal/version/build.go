package version

import (
	"runtime/debug"
	"time"
)

func Build() (commit string, at time.Time, ok bool) {
	info, found := debug.ReadBuildInfo()
	if !found {
		return "", time.Time{}, false
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.time":
			at, _ = time.Parse(time.RFC3339, s.Value)
		}
	}
	return commit, at, commit != "" && !at.IsZero()
}
