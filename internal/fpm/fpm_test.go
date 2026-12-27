package fpm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestScrapeParsesFPMJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("json") != "" || r.URL.Path != "/status" {
			t.Errorf("unexpected request %s", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pool":"www","active processes":7,"listen queue":2,"max children reached":0,"accepted conn":123}`))
	}))
	defer srv.Close()

	status, err := Scrape(context.Background(), &http.Client{Timeout: time.Second}, srv.URL+"/status?json")
	if err != nil {
		t.Fatalf("Scrape: %v", err)
	}
	if status.ActiveProcesses == nil || *status.ActiveProcesses != 7 {
		t.Fatalf("active processes = %v, want 7", status.ActiveProcesses)
	}
	if status.ListenQueue == nil || *status.ListenQueue != 2 {
		t.Fatalf("listen queue = %v, want 2", status.ListenQueue)
	}
}

func TestScrapeRejectsBadResponses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"http error", http.StatusBadGateway, `{}`},
		{"invalid json", http.StatusOK, `not-json`},
		{"missing fields", http.StatusOK, `{"pool":"www"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			if _, err := Scrape(context.Background(), srv.Client(), srv.URL); err == nil {
				t.Fatalf("expected an error for %s", tc.name)
			}
		})
	}
	if _, err := Scrape(context.Background(), nil, "://bad-url"); err == nil {
		t.Fatal("expected invalid URL to fail")
	}
}
