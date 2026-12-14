package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runScript(t *testing.T, dir, script string, stdin []byte) (string, int) {
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return out.String(), ee.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), 0
}

func TestPushFilePlacesFilesLikeCp(t *testing.T) {
	home := t.TempDir()
	os.Mkdir(filepath.Join(home, "existing"), 0o755)
	cases := map[string]string{
		"notes.txt":       "notes.txt",
		"renamed.txt":     "renamed.txt",
		"existing":        "existing/notes.txt",
		"fresh/":          "fresh/notes.txt",
		"deep/dir/n.txt":  "deep/dir/n.txt",
		home + "/abs.txt": home + "/abs.txt",
	}
	for remote, want := range cases {
		placed, code := runScript(t, home, pushFileScript(remote, "notes.txt", 0o640), []byte("hello"))
		if code != 0 {
			t.Fatalf("push to %q exited %d", remote, code)
		}
		if placed != want {
			t.Errorf("push to %q placed %q, want %q", remote, placed, want)
		}
		path := want
		if !filepath.IsAbs(path) {
			path = filepath.Join(home, want)
		}
		b, err := os.ReadFile(path)
		if err != nil || string(b) != "hello" {
			t.Errorf("push to %q: %s holds %q, %v", remote, path, b, err)
		}
	}
}

func pullInto(t *testing.T, home, remote, dest string) (int, error) {
	script := fmt.Sprintf("p=%s; [ -e \"$p\" ] || exit %d; cd \"$(dirname \"$p\")\" && tar -czf - \"$(basename \"$p\")\"", shellQuote(remote), remoteMissingExitCode)
	archive, code := runScript(t, home, script, nil)
	if code != 0 {
		return 0, fmt.Errorf("exit %d", code)
	}
	st, err := os.Stat(dest)
	rename := !strings.HasSuffix(dest, "/") && (err != nil || !st.IsDir())
	return extractTar(strings.NewReader(archive), dest, rename)
}

func TestPullPlacesFilesLikeCp(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "proj", "src"), 0o755)
	os.WriteFile(filepath.Join(home, "proj", "hello.py"), []byte("print('hi')"), 0o644)
	os.WriteFile(filepath.Join(home, "proj", "src", "a.go"), []byte("package a"), 0o644)
	local := t.TempDir()

	if _, err := pullInto(t, home, "proj/hello.py", filepath.Join(local, "renamed.py")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "renamed.py")); string(b) != "print('hi')" {
		t.Fatalf("renamed.py = %q", b)
	}
	if _, err := pullInto(t, home, "proj/hello.py", local); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(local, "hello.py")); err != nil {
		t.Fatal("pulling a file into a directory should keep its name")
	}
	n, err := pullInto(t, home, "proj", filepath.Join(local, "copy"))
	if err != nil || n != 2 {
		t.Fatalf("pull proj to copy: %d files, %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(local, "copy", "src", "a.go")); err != nil {
		t.Fatal("pulling a directory to a new name should rename it")
	}
	if _, err := pullInto(t, home, "proj", local+"/"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(local, "proj", "src", "a.go")); err != nil {
		t.Fatal("pulling a directory into a directory should keep its name")
	}
	if _, err := pullInto(t, home, "nope.txt", local); err == nil || err.Error() != fmt.Sprintf("exit %d", remoteMissingExitCode) {
		t.Fatalf("pulling a missing path: %v", err)
	}
}

func TestPushSkipsGitDirectoryUnlessAsked(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1"), 0o644)
	os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main"), 0o644)
	files, isGit := gitFiles(dir, false)
	if !isGit {
		t.Fatal("not detected as a git repository")
	}
	for _, f := range files {
		if f == ".env" || strings.HasPrefix(f, ".git"+string(filepath.Separator)) {
			t.Fatalf("pushed %s: %v", f, files)
		}
	}
	withGit, _ := gitFiles(dir, true)
	if len(withGit) <= len(files) {
		t.Fatalf(".git was not included: %v", withGit)
	}
}

func TestPluralAndRemoteDisplay(t *testing.T) {
	if plural(1, "file") != "1 file" || plural(3, "file") != "3 files" {
		t.Fatal("plural")
	}
	if remoteDisplay("app/x") != "~/app/x" || remoteDisplay("/tmp/x") != "/tmp/x" {
		t.Fatal("remoteDisplay")
	}
}
