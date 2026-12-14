package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func sharePort(s *Server, token, id string, port int) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/v1/sandboxes/"+id+"/ports", strings.NewReader(`{"port":`+strconv.Itoa(port)+`}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestSharedPortsAreCappedPerSandboxAndPerPerson(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	first := runningSandbox(t, s, alice, "node1")
	for port := 3000; port < 3000+maxSharedPortsPerSandbox; port++ {
		hostPrivatePort(t, s, token, first.ID, port)
	}
	if rec := sharePort(s, token, first.ID, 4000); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "the most one sandbox can") {
		t.Fatalf("one port over the sandbox cap: %d %s", rec.Code, rec.Body)
	}
	if rec := sharePort(s, token, first.ID, 3000); rec.Code != http.StatusOK {
		t.Fatalf("sharing an already shared port again: %d %s", rec.Code, rec.Body)
	}
	req := httptest.NewRequest("POST", "/api/v1/sandboxes/"+first.ID+"/ports/4000/url", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("a private link for one port over the cap: %d %s", rec.Code, rec.Body)
	}
	for i := 1; i < maxSharedPortsPerUser/maxSharedPortsPerSandbox; i++ {
		sb := runningSandbox(t, s, alice, "node1")
		for port := 3000; port < 3000+maxSharedPortsPerSandbox; port++ {
			hostPrivatePort(t, s, token, sb.ID, port)
		}
	}
	last := runningSandbox(t, s, alice, "node1")
	if rec := sharePort(s, token, last.ID, 3000); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "the most one person can") {
		t.Fatalf("one port over the per-person cap: %d %s", rec.Code, rec.Body)
	}
	bob := addUser(t, s, "bob", false)
	if rec := sharePort(s, userToken(t, s, bob), runningSandbox(t, s, bob, "node1").ID, 3000); rec.Code != http.StatusOK {
		t.Fatalf("another person's first port: %d %s", rec.Code, rec.Body)
	}
}

func TestNewCertificatesAreRateLimited(t *testing.T) {
	var b certificateBudget
	now := time.Now()
	for i := range newCertificatesPerHour {
		if wait := b.take("h"+strconv.Itoa(i), now); wait != 0 {
			t.Fatalf("certificate %d refused", i)
		}
	}
	if wait := b.take("h0", now); wait != 0 {
		t.Fatal("asking again for a host that already got its turn was refused")
	}
	wait := b.take("extra", now.Add(time.Minute))
	if wait < 58*time.Minute || wait > time.Hour {
		t.Fatalf("one over the hourly budget waits %s", wait)
	}
	later := now
	for i := newCertificatesPerHour; i < newCertificatesPerWeek; i++ {
		later = later.Add(time.Hour)
		if b.take("h"+strconv.Itoa(i), later) != 0 {
			t.Fatalf("certificate %d refused an hour after the one before", i)
		}
	}
	if wait := b.take("extra", later.Add(2*time.Hour)); wait < 5*24*time.Hour {
		t.Fatalf("one over the weekly budget waits only %s", wait)
	}
	if !strings.Contains(certificateLimitMessage(90*time.Second), "try again in 2m") {
		t.Fatalf("message %q", certificateLimitMessage(90*time.Second))
	}
}

func TestCertificateIssuanceStopsAtTheBudget(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")
	now := time.Now()
	for i := range newCertificatesPerHour {
		s.newCertificates.take("other"+strconv.Itoa(i), now)
	}
	hostPrivatePort(t, s, token, sb.ID, 8000)
	err := s.allowedTLSHost(t.Context(), s.previewHost(sb.ID, 8000))
	if err == nil || !strings.Contains(err.Error(), "try again in") {
		t.Fatalf("a certificate past the budget: %v", err)
	}
	if err := s.allowedTLSHost(t.Context(), s.base.Hostname()); err != nil {
		t.Fatalf("the dashboard's own certificate was refused: %v", err)
	}
}
