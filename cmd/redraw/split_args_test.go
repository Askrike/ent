package main

import "testing"

func TestSplitArgsKeepsSelectorsWithSpacesWhole(t *testing.T) {
	for line, want := range map[string][2]string{
		`click [aria-label="Revoke my token"]`:      {"click", `[aria-label="Revoke my token"]`},
		`[aria-label="Revoke my token"]`:            {`[aria-label="Revoke my token"]`, ""},
		`input[name=key] NS_SETTINGS_TEST`:          {"input[name=key]", "NS_SETTINGS_TEST"},
		`fill [placeholder='Token name'] my laptop`: {"fill", `[placeholder='Token name'] my laptop`},
		`scroll main 900`:                           {"scroll", "main 900"},
	} {
		a, b := splitArgs(line)
		if a != want[0] || b != want[1] {
			t.Errorf("splitArgs(%q) = %q, %q; want %q, %q", line, a, b, want[0], want[1])
		}
	}
	a, b := splitArgs(`[placeholder='Token name'] my laptop`)
	if a != `[placeholder='Token name']` || b != "my laptop" {
		t.Errorf("got %q %q", a, b)
	}
}
