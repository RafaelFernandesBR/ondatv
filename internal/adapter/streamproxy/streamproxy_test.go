package streamproxy

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newSealer(t *testing.T) *Sealer {
	t.Helper()
	s, err := NewSealer(make([]byte, 32), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSealerRoundTripAndTamper(t *testing.T) {
	s := newSealer(t)
	path := s.SealURL("http://host/live/u/secret/1.m3u8")
	token := strings.TrimPrefix(path, PathPrefix)
	got, err := s.Open(token)
	if err != nil || got != "http://host/live/u/secret/1.m3u8" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if strings.Contains(path, "secret") {
		t.Error("token leaks the URL")
	}
	if _, err := s.Open(token[:len(token)-2] + "AA"); !errors.Is(err, ErrBadToken) {
		t.Errorf("tampered token accepted: %v", err)
	}
}

func TestSealerExpiry(t *testing.T) {
	s := newSealer(t)
	token := strings.TrimPrefix(s.SealURL("http://h/x"), PathPrefix)
	s.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := s.Open(token); !errors.Is(err, ErrBadToken) {
		t.Errorf("expired token accepted: %v", err)
	}
}

func TestRewritePlaylist(t *testing.T) {
	base, _ := url.Parse("http://cdn.example/path/live/index.m3u8")
	body := "#EXTM3U\n" +
		"#EXT-X-KEY:METHOD=AES-128,URI=\"keys/k1.bin\"\n" +
		"#EXT-X-MAP:URI=\"init.mp4\"\n" +
		"#EXTINF:4.0,\nseg1.ts\n" +
		"#EXTINF:4.0,\n/abs/seg2.ts\n" +
		"#EXTINF:4.0,\nhttps://other.example/seg3.ts\n"
	seal := func(u string) string { return "<" + u + ">" }
	got := RewritePlaylist(body, base, seal)
	for _, want := range []string{
		`URI="<http://cdn.example/path/live/keys/k1.bin>"`,
		`URI="<http://cdn.example/path/live/init.mp4>"`,
		"<http://cdn.example/path/live/seg1.ts>",
		"<http://cdn.example/abs/seg2.ts>",
		"<https://other.example/seg3.ts>",
		"#EXTINF:4.0,",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rewritten playlist missing %q\n%s", want, got)
		}
	}
}

func TestHandlerRewritesPlaylistAfterRedirectAndForwardsRange(t *testing.T) {
	var gotRange string
	mux := http.NewServeMux()
	mux.HandleFunc("/start.m3u8", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/edge/live.m3u8", http.StatusFound)
	})
	mux.HandleFunc("/edge/live.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream") // sniffed by content, not header
		_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:4,\nseg.ts\n")
	})
	mux.HandleFunc("/movie.mp4", func(w http.ResponseWriter, r *http.Request) {
		gotRange = r.Header.Get("Range")
		w.Header().Set("Content-Range", "bytes 0-3/10")
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "abcd")
	})
	upstream := httptest.NewServer(mux)
	defer upstream.Close()

	s := newSealer(t)
	h := NewHandler(s, upstream.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	root := http.NewServeMux()
	root.Handle("GET /stream/{token}", h)
	proxy := httptest.NewServer(root)
	defer proxy.Close()

	// Playlist: relative segment must resolve against the post-redirect URL.
	resp, err := http.Get(proxy.URL + s.SealURL(upstream.URL+"/start.m3u8"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	segPath := lines[len(lines)-1]
	if !strings.HasPrefix(segPath, PathPrefix) {
		t.Fatalf("segment not proxied: %q", segPath)
	}
	got, err := s.Open(strings.TrimPrefix(segPath, PathPrefix))
	if err != nil || got != upstream.URL+"/edge/seg.ts" {
		t.Errorf("segment target = %q, %v", got, err)
	}

	// VOD: Range, status and Content-Range pass through.
	req, _ := http.NewRequest(http.MethodGet, proxy.URL+s.SealURL(upstream.URL+"/movie.mp4"), nil)
	req.Header.Set("Range", "bytes=0-3")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") != "bytes 0-3/10" || gotRange != "bytes=0-3" {
		t.Errorf("range not forwarded: status=%d cr=%q upstreamRange=%q", resp.StatusCode, resp.Header.Get("Content-Range"), gotRange)
	}

	// Garbage token is rejected.
	resp, _ = http.Get(proxy.URL + "/stream/garbage")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("bad token status = %d, want 403", resp.StatusCode)
	}
}

func TestHandlerSupportsHEADWithRealHeadersAndDLNAHeader(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/movie.mp4", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			// Simulate broken IPTV panel that returns Content-Length: 0 on HEAD.
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", "10")
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "0123456789")
	})
	mux.HandleFunc("/live.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:4,\nseg.ts\n")
	})
	upstream := httptest.NewServer(mux)
	defer upstream.Close()

	s := newSealer(t)
	h := NewHandler(s, upstream.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	root := http.NewServeMux()
	root.Handle("GET /stream/{token}", h)
	proxy := httptest.NewServer(root)
	defer proxy.Close()

	req, _ := http.NewRequest(http.MethodHead, proxy.URL+s.SealURL(upstream.URL+"/movie.mp4"), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK || len(body) != 0 {
		t.Fatalf("HEAD movie status=%d bodyLen=%d", resp.StatusCode, len(body))
	}
	if resp.Header.Get("Content-Type") != "video/mp4" || resp.Header.Get("Content-Length") != "10" || resp.Header.Get("transferMode.dlna.org") != "Streaming" {
		t.Errorf("movie HEAD headers = ct:%q cl:%q dlna:%q", resp.Header.Get("Content-Type"), resp.Header.Get("Content-Length"), resp.Header.Get("transferMode.dlna.org"))
	}

	req2, _ := http.NewRequest(http.MethodHead, proxy.URL+s.SealURL(upstream.URL+"/live.m3u8"), nil)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || len(body2) != 0 || resp2.Header.Get("Content-Type") != "application/vnd.apple.mpegurl" || resp2.Header.Get("Content-Length") == "0" {
		t.Errorf("live HEAD = status:%d bodyLen:%d ct:%q cl:%q", resp2.StatusCode, len(body2), resp2.Header.Get("Content-Type"), resp2.Header.Get("Content-Length"))
	}
}
