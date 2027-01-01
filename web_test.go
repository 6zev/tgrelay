package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestHealthHandler(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "relays.json"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.AddRule(1, 2); err != nil {
		t.Fatalf("add: %v", err)
	}

	handler := healthHandler(store, time.Now().Add(-time.Minute))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "ok" {
		t.Fatalf("/healthz body = %q, want ok", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/ status = %d, want 200", rec.Code)
	}

	var status struct {
		Service string `json:"service"`
		Sources int    `json:"sources"`
		Rules   int    `json:"rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("status body is not json: %v", err)
	}
	if status.Rules != 1 || status.Sources != 1 {
		t.Fatalf("status = %+v, want one source and one rule", status)
	}

	// Chat ids must never appear on a page that may be public.
	if got := rec.Body.String(); got == "" || contains(got, "\"1\"") || contains(got, "target") {
		t.Fatalf("status body leaks rule details: %s", got)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/nope status = %d, want 404", rec.Code)
	}
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
