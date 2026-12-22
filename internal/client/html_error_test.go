package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAnHTMLErrorPageIsNotPrintedAsTheMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("<!DOCTYPE html><html><head><title>Page not found</title></head><body>" + strings.Repeat("x", 5000) + "</body></html>"))
	}))
	defer srv.Close()
	err := Public(context.Background(), srv.URL+"/sessions", http.MethodGet, "/api/v1/status", nil, nil)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Message != "404 Not Found" {
		t.Fatalf("got %v", err)
	}
}

func TestARefusalLinkIsPartOfTheMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"error":"Out of credit.","code":"start_refused","link":{"label":"Open billing","href":"https://ent.example.com/x/billing/portal"}}`))
	}))
	defer srv.Close()
	err := Public(context.Background(), srv.URL, http.MethodPost, "/api/v1/sandboxes", nil, nil)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Message != "Out of credit. Open billing: https://ent.example.com/x/billing/portal" {
		t.Fatalf("got %v", err)
	}
}

func TestAProxyThatCannotReachTheServerIsExplainedAndReadsRetry(t *testing.T) {
	var seen atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	saved := readRetryDelays
	readRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { readRetryDelays = saved }()
	c, _ := New(Config{URL: srv.URL, Token: "ent_test"})
	if _, err := c.ListRoutines(context.Background()); err != nil {
		t.Fatalf("a read after two 502s from the proxy: %v", err)
	}
	seen.Store(-100)
	err := c.DeleteRoutine(context.Background(), "nightly")
	var unreachable *UnreachableError
	if !errors.As(err, &unreachable) || unreachable.MaybeDone || !strings.Contains(err.Error(), "not answering behind its proxy (502 Bad Gateway)") {
		t.Fatalf("got %v", err)
	}
	err = Public(context.Background(), srv.URL, http.MethodPost, "/api/v1/sandboxes", nil, nil)
	if !errors.As(err, &unreachable) || !unreachable.MaybeDone || !strings.Contains(err.Error(), "may already have done this, so check before you try again") {
		t.Fatalf("a POST that met a 502 could have been done by a server that died before answering, got %v", err)
	}
}

func TestAServerErrorWithAMessageIsStillShown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "GitHub rejected the manifest conversion", http.StatusBadGateway)
	}))
	defer srv.Close()
	err := Public(context.Background(), srv.URL, http.MethodPost, "/api/v1/x", nil, nil)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadGateway || ae.Message != "GitHub rejected the manifest conversion" {
		t.Fatalf("got %v", err)
	}
}
