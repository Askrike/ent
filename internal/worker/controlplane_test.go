package worker

import (
	"errors"
	"testing"
)

func TestCheckControlPlaneURL(t *testing.T) {
	allowed := []string{"https://ent.example.com", "http://localhost:8080", "http://LOCALHOST", "http://127.0.0.1:8080", "http://[::1]:8080"}
	for _, u := range allowed {
		if err := CheckControlPlaneURL(u, false); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	insecure := []string{"http://ent.example.com", "http://192.168.1.10:8080", "http://127.example.com", "http://localhost.example.com"}
	for _, u := range insecure {
		if err := CheckControlPlaneURL(u, false); !errors.Is(err, ErrInsecureControlPlane) {
			t.Errorf("%s: want an insecure URL error, got %v", u, err)
		}
		if err := CheckControlPlaneURL(u, true); err != nil {
			t.Errorf("%s with --insecure-http: %v", u, err)
		}
	}
	for _, u := range []string{"", "ent.example.com", "ftp://ent.example.com", "ws://ent.example.com"} {
		if err := CheckControlPlaneURL(u, true); err == nil {
			t.Errorf("%q was accepted", u)
		}
	}
}
