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

func TestRedirectCacheExpiryAndBound(t *testing.T) {
	c := newRedirectCache(time.Minute, 2)
	now := time.Now()
	c.now = func() time.Time { return now }

	c.put("a", "A")
	if got, ok := c.get("a"); !ok || got != "A" {
		t.Fatalf("get = %q, %v", got, ok)
	}
	now = now.Add(2 * time.Minute)
	if _, ok := c.get("a"); ok {
		t.Error("expired entry still served")
	}

	c.put("x", "X")
	c.put("y", "Y")
	c.put("z", "Z") // over the bound: something must be evicted
	if len(c.m) > 2 {
		t.Errorf("cache grew past its bound: %d", len(c.m))
	}
	c.drop("z")
	if _, ok := c.get("z"); ok {
		t.Error("dropped entry still served")
	}
}

// panel mimics a provider that logs in on /start and serves from an edge URL.
type panel struct {
	start, edge atomic.Int32
	edgeStatus  atomic.Int32 // 0 means serve normally
}

func (p *panel) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/start.m3u8", func(w http.ResponseWriter, r *http.Request) {
		p.start.Add(1)
		http.Redirect(w, r, "/edge/live.m3u8", http.StatusFound)
	})
	mux.HandleFunc("/edge/live.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		p.edge.Add(1)
		if code := int(p.edgeStatus.Load()); code != 0 {
			http.Error(w, "expired", code)
			return
		}
		_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:4,\nseg.ts\n")
	})
	return mux
}

func proxyFor(t *testing.T, upstream *httptest.Server) (*Sealer, *httptest.Server) {
	t.Helper()
	s := newSealer(t)
	root := http.NewServeMux()
	root.Handle("GET /stream/{token}", NewHandler(s, upstream.Client(), slog.New(slog.NewTextHandler(io.Discard, nil))))
	srv := httptest.NewServer(root)
	t.Cleanup(srv.Close)
	return s, srv
}

func fetchBody(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestPlaylistRefreshReusesResolvedRedirect(t *testing.T) {
	p := &panel{}
	upstream := httptest.NewServer(p.handler())
	defer upstream.Close()
	s, proxy := proxyFor(t, upstream)

	// The player keeps asking for the same proxied URL, as hls.js does when refreshing.
	url := proxy.URL + s.SealURL(upstream.URL+"/start.m3u8")
	for i := 0; i < 4; i++ {
		if code, body := fetchBody(t, url); code != http.StatusOK || !strings.HasPrefix(body, "#EXTM3U") {
			t.Fatalf("refresh %d: %d %q", i, code, body)
		}
	}
	if got := p.start.Load(); got != 1 {
		t.Errorf("provider login hit %d times, want 1 (redirect should be reused)", got)
	}
	if got := p.edge.Load(); got != 4 {
		t.Errorf("edge hit %d times, want 4", got)
	}
}

func TestStaleRedirectFallsBackToOriginalURL(t *testing.T) {
	p := &panel{}
	upstream := httptest.NewServer(p.handler())
	defer upstream.Close()
	s, proxy := proxyFor(t, upstream)
	url := proxy.URL + s.SealURL(upstream.URL+"/start.m3u8")

	if code, _ := fetchBody(t, url); code != http.StatusOK { // caches the edge URL
		t.Fatalf("first request status %d", code)
	}
	// Edge rejects once (expired session); the proxy must log in again and succeed.
	p.edgeStatus.Store(http.StatusForbidden)
	go func() {
		time.Sleep(50 * time.Millisecond)
		p.edgeStatus.Store(0)
	}()
	deadline := time.Now().Add(2 * time.Second)
	var code int
	for time.Now().Before(deadline) {
		if code, _ = fetchBody(t, url); code == http.StatusOK {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code != http.StatusOK {
		t.Fatalf("never recovered, last status %d", code)
	}
	if got := p.start.Load(); got < 2 {
		t.Errorf("expected a second login after the stale shortcut, got %d", got)
	}
}
