package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/time/rate"
)

func rateLimitedStatus(handler http.Handler, remoteAddr, forwardedFor string) int {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = remoteAddr
	if forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", forwardedFor)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code
}

func TestRateLimitIsPerClientNotPerConnection(t *testing.T) {
	limiter := NewIPRateLimiter(rate.Limit(1), 2)
	handler := RateLimit(limiter)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	// The same client on three connections (three source ports) shares one budget
	codes := []int{
		rateLimitedStatus(handler, "10.0.0.1:1001", ""),
		rateLimitedStatus(handler, "10.0.0.1:1002", ""),
		rateLimitedStatus(handler, "10.0.0.1:1003", ""),
	}
	want := []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests}
	for i := range want {
		if codes[i] != want[i] {
			t.Fatalf("statuses = %v, want %v", codes, want)
		}
	}

	// Another client is not affected
	if code := rateLimitedStatus(handler, "10.0.0.2:1001", ""); code != http.StatusOK {
		t.Errorf("status for another client = %d, want 200", code)
	}

	// Behind a proxy the client is identified by X-Forwarded-For
	if code := rateLimitedStatus(handler, "10.0.0.9:5000", "10.0.0.1"); code != http.StatusTooManyRequests {
		t.Errorf("status for the limited client behind a proxy = %d, want 429", code)
	}
}
