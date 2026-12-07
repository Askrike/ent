package server

import "testing"

func TestSessionFolder(t *testing.T) {
	for in, want := range map[string]string{"": "/home/user", "~": "/home/user", "~/app": "/home/user/app", "app/web": "/home/user/app/web", "/srv/x/../y": "/srv/y"} {
		got, err := sessionFolder(in)
		if err != nil || got != want {
			t.Fatalf("sessionFolder(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := sessionFolder("/tmp/a\nb"); err == nil {
		t.Fatal("newline accepted")
	}
}

func TestNewSessionID(t *testing.T) {
	id := newSessionID()
	if !sessionIDPattern.MatchString(id) || len(id) != 36 || id[14] != '4' {
		t.Fatalf("bad id %q", id)
	}
}
