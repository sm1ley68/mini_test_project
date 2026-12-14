package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestManagerAccessInLocalDemo(t *testing.T) {
	tests := []struct {
		name string
		demo bool
		url  string
		want int
	}{
		{"default login", false, "http://127.0.0.1:8766", http.StatusUnauthorized},
		{"demo loopback", true, "http://127.0.0.1:8766", http.StatusNoContent},
		{"demo localhost", true, "http://localhost:8766", http.StatusNoContent},
		{"demo IPv6", true, "http://[::1]:8766", http.StatusNoContent},
		{"demo non-local host", true, "http://example.test", http.StatusUnauthorized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := &App{demoAccess: test.demo}
			handler := app.manager(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			result := httptest.NewRecorder()
			handler(result, httptest.NewRequest(http.MethodGet, test.url, nil))
			if result.Code != test.want {
				t.Fatalf("got %d, want %d", result.Code, test.want)
			}
		})
	}
}

func TestLocalDemoDoesNotIssuePasswordSession(t *testing.T) {
	app := &App{demoAccess: true}
	result := httptest.NewRecorder()
	app.login(result, httptest.NewRequest(http.MethodPost, "http://localhost:8766/api/session", nil))
	if result.Code != http.StatusForbidden || result.Header().Get("Set-Cookie") != "" {
		t.Fatalf("demo login returned %d and cookie %q", result.Code, result.Header().Get("Set-Cookie"))
	}
}
