package httpx_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mjun0812/github-metrics/internal/httpx"
)

// A 5xx that survives every retry must surface as a typed *StatusError
// so callers (dataprovider batch halving) can classify it as transient.
func TestClient_Exhausted5xxWrapsStatusError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer srv.Close()

	c := httpx.New(httpx.Options{MaxRetries: 1, MinBackoff: time.Millisecond, MaxBackoff: time.Millisecond})
	_, _, err := c.Get(context.Background(), srv.URL, nil)
	var serr *httpx.StatusError
	if !errors.As(err, &serr) {
		t.Fatalf("err = %v, want *httpx.StatusError", err)
	}
	if serr.StatusCode != http.StatusBadGateway || !serr.Transient() {
		t.Fatalf("StatusError = %+v, want transient 502", serr)
	}
}

// WithoutServerErrorRetries returns a 5xx after a single attempt.
func TestClient_WithoutServerErrorRetries(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer srv.Close()

	c := httpx.New(httpx.Options{MaxRetries: 4, MinBackoff: time.Millisecond, MaxBackoff: time.Millisecond})
	// Not retried means the 5xx response is handed straight back (as for
	// 4xx), leaving classification to the caller.
	_, resp, err := c.Get(httpx.WithoutServerErrorRetries(context.Background()), srv.URL, nil)
	if err != nil {
		t.Fatalf("err = %v, want the 502 response", err)
	}
	if resp == nil || resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("resp = %v, want 502", resp)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1", got)
	}
}
