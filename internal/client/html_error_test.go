package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
