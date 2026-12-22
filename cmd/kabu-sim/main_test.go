package main

import "testing"

func TestCookieSecure(t *testing.T) {
	for raw, want := range map[string]bool{"": true, "  ": true, "true": true, "1": true, " false ": false, "0": false} {
		got, err := cookieSecure(raw)
		if err != nil || got != want {
			t.Errorf("cookieSecure(%q) = %v, %v; want %v", raw, got, err, want)
		}
	}
	for _, raw := range []string{"ture", "yes", "on"} {
		if _, err := cookieSecure(raw); err == nil {
			t.Errorf("cookieSecure(%q) accepted an unreadable value", raw)
		}
	}
}

func TestCheckCollectorToken(t *testing.T) {
	for _, token := range []string{"", "dev-internal-token", "change-me-internal-token"} {
		if checkCollectorToken(token) == nil {
			t.Errorf("checkCollectorToken(%q) accepted a value that is not a secret", token)
		}
	}
	if err := checkCollectorToken("5f0c2d"); err != nil {
		t.Errorf("own token refused: %v", err)
	}
}

func TestHealthURL(t *testing.T) {
	for addr, want := range map[string]string{
		":8080":          "http://127.0.0.1:8080/api/v1/health",
		":9000":          "http://127.0.0.1:9000/api/v1/health",
		"0.0.0.0:9000":   "http://127.0.0.1:9000/api/v1/health",
		"[::]:9000":      "http://127.0.0.1:9000/api/v1/health",
		"[::1]:9000":     "http://[::1]:9000/api/v1/health",
		"192.0.2.4:9000": "http://192.0.2.4:9000/api/v1/health",
	} {
		if got, err := healthURL(addr); err != nil || got != want {
			t.Errorf("healthURL(%q) = %q, %v; want %q", addr, got, err, want)
		}
	}
	if _, err := healthURL("9000"); err == nil {
		t.Error("an address without a port separator was accepted")
	}
}
