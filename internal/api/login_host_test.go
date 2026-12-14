package api

import "testing"

func TestLoginHostKeepsOnlyTheHost(t *testing.T) {
	for in, want := range map[string]string{"localhost:8123": "localhost", "https://www.Example.com/login": "example.com", "example.com/login": "example.com", " github.com ": "github.com"} {
		if got := LoginHost(in); got != want {
			t.Fatalf("%q gave %q, want %q", in, got, want)
		}
	}
}
