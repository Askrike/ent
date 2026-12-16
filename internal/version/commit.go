package version

import (
	"regexp"
	"strings"
)

var describeCommit = regexp.MustCompile(`(?:^|-g)([0-9a-f]{7,40})(?:-dirty)?$`)

func Commit() string {
	if commit, _, ok := Build(); ok {
		return commit
	}
	return CommitOf(Version)
}

func CommitOf(v string) string {
	m := describeCommit.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return ""
	}
	return m[1]
}

func SameCommit(a, b string) bool {
	if len(a) < 7 || len(b) < 7 {
		return false
	}
	n := min(len(a), len(b))
	return strings.EqualFold(a[:n], b[:n])
}
