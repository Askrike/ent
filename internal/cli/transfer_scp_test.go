package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestTransferAcceptsTheSCPForm(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	pushCases := []struct{ in, want []string }{
		{[]string{"notes.txt", "mossy-oak:/tmp/"}, []string{"mossy-oak", "notes.txt", "/tmp/"}},
		{[]string{"notes.txt", "mossy-oak:"}, []string{"mossy-oak", "notes.txt"}},
		{[]string{"mossy-oak", "notes.txt"}, []string{"mossy-oak", "notes.txt"}},
		{[]string{"missing.txt", "mossy-oak:app"}, []string{"missing.txt", "mossy-oak:app"}},
		{[]string{"mossy-oak", "notes.txt", "a:b"}, []string{"mossy-oak", "notes.txt", "a:b"}},
	}
	for _, c := range pushCases {
		if got := pushArgsFromSCPForm(c.in); !slices.Equal(got, c.want) {
			t.Errorf("push %v = %v, want %v", c.in, got, c.want)
		}
	}
	pullCases := []struct{ in, want []string }{
		{[]string{"mossy-oak:app/dist", "./dist"}, []string{"mossy-oak", "app/dist", "./dist"}},
		{[]string{"mossy-oak:/var/log/syslog"}, []string{"mossy-oak", "/var/log/syslog"}},
		{[]string{"mossy-oak", "app/dist"}, []string{"mossy-oak", "app/dist"}},
		{[]string{"mossy-oak:"}, []string{"mossy-oak:"}},
	}
	for _, c := range pullCases {
		if got := pullArgsFromSCPForm(c.in); !slices.Equal(got, c.want) {
			t.Errorf("pull %v = %v, want %v", c.in, got, c.want)
		}
	}
}
