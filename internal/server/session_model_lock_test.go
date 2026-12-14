package server

import "testing"

func TestModelSwitchesForOneSessionShareALock(t *testing.T) {
	s := &Server{}
	if s.modelSwitchLock("sb1", "a") != s.modelSwitchLock("sb1", "a") {
		t.Fatal("two switches on the same session got different locks")
	}
	if s.modelSwitchLock("sb1", "a") == s.modelSwitchLock("sb1", "b") {
		t.Fatal("switches on different sessions share a lock")
	}
}
