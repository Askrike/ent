package version

import "testing"

func TestCommitOf(t *testing.T) {
	for in, want := range map[string]string{
		"v1.2.0-3-gabc1234":       "abc1234",
		"desktop-20-gf124c38":     "f124c38",
		"v1.2.0-3-gabc1234-dirty": "abc1234",
		"4732f64":                 "4732f64",
		"v1.2.0":                  "",
		"dev":                     "",
	} {
		if got := CommitOf(in); got != want {
			t.Errorf("CommitOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameCommit(t *testing.T) {
	if !SameCommit("f124c38", "f124c38d0e1f2a3b4c5d6e7f8a9b0c1d2e3f4a5b") {
		t.Error("an abbreviation should match its full hash")
	}
	if SameCommit("f124c38", "4732f64") || SameCommit("", "") {
		t.Error("different or empty commits should not match")
	}
}
