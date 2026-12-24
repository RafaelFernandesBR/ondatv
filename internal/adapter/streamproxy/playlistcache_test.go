package streamproxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPlaylistCacheFallbackOnTransientError(t *testing.T) {
	var fail atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\nseg1.ts\n")
	}))
	defer upstream.Close()

	s := newSealer(t)
	h := NewHandler(s, upstream.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	h.transientRetryDelays = []time.Duration{time.Millisecond}
	root := http.NewServeMux()
	root.Handle("GET /stream/{token}", h)
	proxy := httptest.NewServer(root)
	defer proxy.Close()

	u := proxy.URL + s.SealURL(upstream.URL+"/live.m3u8")
	code, first := fetchBody(t, u)
	if code != http.StatusOK || !strings.HasPrefix(first, "#EXTM3U") {
		t.Fatalf("initial fetch = %d %q", code, first)
	}

	// Now upstream fails with 502; proxy must serve the cached playlist instead of 502.
	fail.Store(true)
	code2, second := fetchBody(t, u)
	if code2 != http.StatusOK || second != first {
		t.Fatalf("fallback fetch = %d %q, want 200 matching cached playlist", code2, second)
	}

	snap := h.Diagnostics().Snapshot()
	if snap.Counters.PlaylistFallbacks != 1 {
		t.Errorf("PlaylistFallbacks = %d, want 1", snap.Counters.PlaylistFallbacks)
	}
}

func TestPlaylistCacheExpiry(t *testing.T) {
	c := newPlaylistCache(10*time.Second, 2)
	now := time.Now()
	c.now = func() time.Time { return now }

	c.put("a", "#EXTM3U\na")
	if _, ok := c.get("a"); !ok {
		t.Fatal("expected cached entry")
	}
	now = now.Add(11 * time.Second)
	if _, ok := c.get("a"); ok {
		t.Fatal("expired entry still returned")
	}
}
