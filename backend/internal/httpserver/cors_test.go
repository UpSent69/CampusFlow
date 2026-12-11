package httpserver

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCORSPreflightAllowsOnlyExplicitOriginAndHeaders(t *testing.T) {
	router := NewRouter(slog.New(slog.NewTextHandler(io.Discard, nil)), fakePinger{}, time.Second, RouterOptions{AllowedOrigins: []string{"https://campus.example.edu"}})
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", "https://campus.example.edu")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "content-type,x-csrf-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected preflight 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://campus.example.edu" || rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("unexpected CORS headers: %v", rec.Header())
	}
	if rec.Header().Get("Access-Control-Allow-Origin") == "*" {
		t.Fatal("wildcard origin must never be used with credentials")
	}
}

func TestCORSRejectsUnlistedOrigin(t *testing.T) {
	router := NewRouter(slog.New(slog.NewTextHandler(io.Discard, nil)), fakePinger{}, time.Second, RouterOptions{AllowedOrigins: []string{"https://campus.example.edu"}})
	req := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("disallowed origin must not receive CORS permission")
	}
}

func TestCORSAllowsSameOriginBehindTrustedTLSProxy(t *testing.T) {
	_, proxyNetwork, err := net.ParseCIDR("172.30.240.254/32")
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		fakePinger{},
		time.Second,
		RouterOptions{
			AllowedOrigins: []string{"http://localhost:8081"},
			TrustedProxies: []*net.IPNet{proxyNetwork},
		},
	)

	req := httptest.NewRequest(http.MethodPost, "http://backend:8080/api/v1/demo/availability", nil)
	req.Host = "campus.example.edu"
	req.RemoteAddr = "172.30.240.254:43122"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://campus.example.edu")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("same-origin request was rejected before routing: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCORSRejectsCrossOriginBehindTrustedProxy(t *testing.T) {
	_, proxyNetwork, err := net.ParseCIDR("172.30.240.254/32")
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		fakePinger{},
		time.Second,
		RouterOptions{
			AllowedOrigins: []string{"http://localhost:8081"},
			TrustedProxies: []*net.IPNet{proxyNetwork},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "http://backend:8080/health/live", nil)
	req.Host = "campus.example.edu"
	req.RemoteAddr = "172.30.240.254:43122"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://attacker.example")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected cross-origin request to be rejected, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCORSDoesNotTrustForwardedProtoFromUntrustedRemote(t *testing.T) {
	_, proxyNetwork, err := net.ParseCIDR("172.30.240.254/32")
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		fakePinger{},
		time.Second,
		RouterOptions{
			AllowedOrigins: []string{"http://localhost:8081"},
			TrustedProxies: []*net.IPNet{proxyNetwork},
		},
	)

	req := httptest.NewRequest(http.MethodGet, "http://backend:8080/health/live", nil)
	req.Host = "campus.example.edu"
	req.RemoteAddr = "203.0.113.15:43122"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://campus.example.edu")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("untrusted forwarded proto must not authorize same-origin, got %d", rec.Code)
	}
}
