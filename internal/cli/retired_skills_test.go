package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRetiredSkillsAreRemovedOnlyWhenTheyAreOurs(t *testing.T) {
	dir := t.TempDir()
	ours := filepath.Join(dir, "bat-desktop")
	theirs := filepath.Join(dir, "bat-sandboxes")
	os.MkdirAll(ours, 0o755)
	os.MkdirAll(theirs, 0o755)
	os.WriteFile(filepath.Join(ours, "SKILL.md"), []byte("---\nname: bat-desktop\ndescription: Use the desktop and Chrome inside a båt sandbox\n---\n"), 0o644)
	os.WriteFile(filepath.Join(theirs, "SKILL.md"), []byte("---\nname: bat-sandboxes\ndescription: my own notes\n---\n"), 0o644)
	removeRetiredSkills(dir)
	if _, err := os.Stat(ours); !os.IsNotExist(err) {
		t.Fatal("the old bat-desktop skill was kept")
	}
	if _, err := os.Stat(theirs); err != nil {
		t.Fatal("a skill the user wrote was removed")
	}
}

func TestNoShippedSkillIsRetired(t *testing.T) {
	for _, name := range batSkillNames() {
		for _, retired := range retiredSkillNames {
			if name == retired {
				t.Fatalf("%s ships and is retired, so every install would delete it", name)
			}
		}
	}
}
