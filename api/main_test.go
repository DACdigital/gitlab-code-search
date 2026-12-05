package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoutes(t *testing.T) {
	mux := newMux()
	for path, want := range map[string]int{
		"/healthz":         http.StatusOK,
		"/app/api/healthz": http.StatusOK,
		"/app/api/search":  http.StatusNotImplemented,
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}
