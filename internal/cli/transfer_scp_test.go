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
		{[]string{"notes.txt", "salty-sloop:/tmp/"}, []string{"salty-sloop", "notes.txt", "/tmp/"}},
		{[]string{"notes.txt", "salty-sloop:"}, []string{"salty-sloop", "notes.txt"}},
		{[]string{"salty-sloop", "notes.txt"}, []string{"salty-sloop", "notes.txt"}},
		{[]string{"missing.txt", "salty-sloop:app"}, []string{"missing.txt", "salty-sloop:app"}},
		{[]string{"salty-sloop", "notes.txt", "a:b"}, []string{"salty-sloop", "notes.txt", "a:b"}},
	}
	for _, c := range pushCases {
		if got := pushArgsFromSCPForm(c.in); !slices.Equal(got, c.want) {
			t.Errorf("push %v = %v, want %v", c.in, got, c.want)
		}
	}
	pullCases := []struct{ in, want []string }{
		{[]string{"salty-sloop:app/dist", "./dist"}, []string{"salty-sloop", "app/dist", "./dist"}},
		{[]string{"salty-sloop:/var/log/syslog"}, []string{"salty-sloop", "/var/log/syslog"}},
		{[]string{"salty-sloop", "app/dist"}, []string{"salty-sloop", "app/dist"}},
		{[]string{"salty-sloop:"}, []string{"salty-sloop:"}},
	}
	for _, c := range pullCases {
		if got := pullArgsFromSCPForm(c.in); !slices.Equal(got, c.want) {
			t.Errorf("pull %v = %v, want %v", c.in, got, c.want)
		}
	}
}
