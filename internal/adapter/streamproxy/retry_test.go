package streamproxy

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// busyPanel refuses the first `busy` requests with `status`, then serves a playlist.
func busyPanel(busy int32, status int) (*httptest.Server, *atomic.Int32) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) <= busy {
			http.Error(w, "busy", status)
			return
		}
		_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:4,\nseg.ts\n")
	}))
	return srv, &hits
}

func retryingProxy(t *testing.T, upstream *httptest.Server, delays ...time.Duration) (*Sealer, *httptest.Server) {
	t.Helper()
	s := newSealer(t)
	h := NewHandler(s, upstream.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.retryDelays = delays
	root := http.NewServeMux()
	root.Handle("GET /stream/{token}", h)
	srv := httptest.NewServer(root)
	t.Cleanup(srv.Close)
	return s, srv
}

func TestRetriesWhenProviderIsBusyThenSucceeds(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests} {
		up, hits := busyPanel(2, status)
		s, proxy := retryingProxy(t, up, time.Millisecond, time.Millisecond)
		code, body := fetchBody(t, proxy.URL+s.SealURL(up.URL+"/x.m3u8"))
		up.Close()
		if code != http.StatusOK || body == "" {
			t.Errorf("status %d: got %d %q, want 200 after retries", status, code, body)
		}
		if hits.Load() != 3 {
			t.Errorf("status %d: provider hit %d times, want 3", status, hits.Load())
		}
	}
}

func TestRetriesOnTransient5xxErrors(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		up, hits := busyPanel(2, status)
		s := newSealer(t)
		h := NewHandler(s, up.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
		h.transientRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
		root := http.NewServeMux()
		root.Handle("GET /stream/{token}", h)
		proxy := httptest.NewServer(root)

		code, body := fetchBody(t, proxy.URL+s.SealURL(up.URL+"/x.m3u8"))
		proxy.Close()
		up.Close()
		if code != http.StatusOK || body == "" {
			t.Errorf("status %d: got %d %q, want 200 after retries", status, code, body)
		}
		if hits.Load() != 3 {
			t.Errorf("status %d: provider hit %d times, want 3", status, hits.Load())
		}
	}
}

func TestGivesUpAfterConfiguredRetries(t *testing.T) {
	up, hits := busyPanel(100, http.StatusForbidden)
	defer up.Close()
	s, proxy := retryingProxy(t, up, time.Millisecond, time.Millisecond)
	code, _ := fetchBody(t, proxy.URL+s.SealURL(up.URL+"/x.m3u8"))
	if code != http.StatusForbidden {
		t.Errorf("status = %d, want the provider's 403 passed through", code)
	}
	if hits.Load() != 3 {
		t.Errorf("provider hit %d times, want 1 try + 2 retries", hits.Load())
	}
}

func TestDoesNotRetryOtherErrors(t *testing.T) {
	up, hits := busyPanel(100, http.StatusNotFound)
	defer up.Close()
	s, proxy := retryingProxy(t, up, time.Millisecond, time.Millisecond)
	if code, _ := fetchBody(t, proxy.URL+s.SealURL(up.URL+"/x.m3u8")); code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", code)
	}
	if hits.Load() != 1 {
		t.Errorf("404 was retried: %d hits", hits.Load())
	}
}

func TestStopsRetryingWhenViewerLeaves(t *testing.T) {
	up, hits := busyPanel(100, http.StatusForbidden)
	defer up.Close()
	s, proxy := retryingProxy(t, up, time.Hour, time.Hour) // would block for hours if not cancelled

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, proxy.URL+s.SealURL(up.URL+"/x.m3u8"), nil)
	start := time.Now()
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
	if time.Since(start) > 2*time.Second {
		t.Error("request did not end when the viewer left")
	}
	time.Sleep(100 * time.Millisecond)
	if hits.Load() != 1 {
		t.Errorf("provider hit %d times after the viewer left, want 1", hits.Load())
	}
}
