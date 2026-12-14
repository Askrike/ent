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
