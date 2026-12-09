package api

import (
	"slices"
	"testing"
)

func TestApplyTools(t *testing.T) {
	if got := ApplyTools(nil, nil); len(got) != 0 {
		t.Fatalf("no changes should keep every tool on, got %v", got)
	}
	off := ApplyTools(nil, map[string]bool{ToolAndroid: false, ToolDesktop: false})
	if !slices.Equal(off, []string{ToolAndroid, ToolDesktop}) {
		t.Fatalf("turning two tools off = %v", off)
	}
	back := ApplyTools(off, map[string]bool{ToolDesktop: true})
	if !slices.Equal(back, []string{ToolAndroid}) {
		t.Fatalf("turning desktop back on = %v", back)
	}
	states := ToolStates(back)
	if states[ToolAndroid] || !states[ToolDesktop] || !states[ToolBrowser] || !states[ToolDevTools] {
		t.Fatalf("states = %v", states)
	}
}

func TestValidateTools(t *testing.T) {
	if err := ValidateTools(map[string]bool{ToolBrowser: false}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateTools(map[string]bool{"ios": true}); err == nil {
		t.Fatal("an unknown tool must be rejected")
	}
}
