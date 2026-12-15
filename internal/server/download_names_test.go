package server

import "testing"

func TestDownloadNames(t *testing.T) {
	allowed := []string{"ent-linux-amd64", "ent-agent-linux-arm64", "ent-windows-amd64.exe", "ent-desktop-linux-x86_64", "ent-desktop-windows-x86_64.exe", "ent-desktop-macos-universal", "ent-linux-amd64.sig", "ent-windows-arm64.exe.sig"}
	for _, name := range allowed {
		if !downloadRe.MatchString(name) {
			t.Errorf("%s should be downloadable", name)
		}
	}
	refused := []string{"../etc/passwd", "ent-desktop-linux-x86_64.exe", "ent-desktop", "ent-linux-amd64/x", "ent-desktop-macos-universal.sig", "ent-linux-amd64.sig.sig"}
	for _, name := range refused {
		if downloadRe.MatchString(name) {
			t.Errorf("%s should not be downloadable", name)
		}
	}
}
