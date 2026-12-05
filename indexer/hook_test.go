package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHookHandler(t *testing.T) {
	cases := []struct {
		name, secret, token string
		want                int
	}{
		{"no secret configured", "", "anything", http.StatusServiceUnavailable},
		{"missing token", "s3", "", http.StatusUnauthorized},
		{"wrong token", "s3", "nope", http.StatusUnauthorized},
		{"prefix of secret", "s3cret", "s3", http.StatusUnauthorized},
		{"valid token", "s3", "s3", http.StatusAccepted},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/hooks/gitlab", nil)
			if c.token != "" {
				req.Header.Set("X-Gitlab-Token", c.token)
			}
			rec := httptest.NewRecorder()
			hookHandler(c.secret).ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status = %d, want %d", rec.Code, c.want)
			}
		})
	}
}
