package streamproxy

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRelayHEADHeaders(t *testing.T) {
	s := newSealer(t)
	h := NewHandler(s, http.DefaultClient, slog.New(slog.NewTextHandler(io.Discard, nil)))
	relay := NewRelayHandler(h, 1)
	root := http.NewServeMux()
	root.Handle("GET /live/{token}", relay)
	srv := httptest.NewServer(root)
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodHead, srv.URL+s.SealLiveURL("http://example.test/live.m3u8"), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD status = %d", resp.StatusCode)
	}
	if resp.Header.Get("Content-Type") != "video/vnd.dlna.mpeg-tts" || resp.Header.Get("transferMode.dlna.org") != "Streaming" {
		t.Errorf("headers = ct:%q dlna:%q", resp.Header.Get("Content-Type"), resp.Header.Get("transferMode.dlna.org"))
	}
	if resp.Header.Get("Content-Length") == "0" {
		t.Errorf("HEAD must not advertise Content-Length: 0")
	}
}

func TestRelayHLSSurvivesEdge404Rotation(t *testing.T) {
	var originHits atomic.Int32
	pkt1 := makeTSPacket(1)
	pkt2 := makeTSPacket(2)

	mux := http.NewServeMux()
	mux.HandleFunc("/origin.m3u8", func(w http.ResponseWriter, r *http.Request) {
		n := originHits.Add(1)
		if n == 1 {
			http.Redirect(w, r, "/edge1/list.m3u8", http.StatusFound)
			return
		}
		http.Redirect(w, r, "/edge2/list.m3u8", http.StatusFound)
	})
	mux.HandleFunc("/edge1/list.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\nseg1.ts\n#EXTINF:1,\nseg2.ts\n")
	})
	mux.HandleFunc("/edge1/seg1.ts", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(pkt1)
	})
	mux.HandleFunc("/edge1/seg2.ts", func(w http.ResponseWriter, _ *http.Request) {
		// Edge 1 expired mid-stream -> returns 404!
		http.NotFound(w, nil)
	})
	mux.HandleFunc("/edge2/list.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\nseg2.ts\n")
	})
	mux.HandleFunc("/edge2/seg2.ts", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(pkt2)
	})

	upstream := httptest.NewServer(mux)
	defer upstream.Close()

	s := newSealer(t)
	h := NewHandler(s, upstream.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	relay := NewRelayHandler(h, 1)
	relay.reconnectDelays = []time.Duration{10 * time.Millisecond}
	relay.stallTimeout = 500 * time.Millisecond

	root := http.NewServeMux()
	root.Handle("GET /live/{token}", relay)
	srv := httptest.NewServer(root)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+s.SealLiveURL(upstream.URL+"/origin.m3u8"), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	want := append(append([]byte(nil), pkt1...), pkt2...)
	got := make([]byte, len(want))
	if _, err := io.ReadFull(resp.Body, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	cancel()

	if !bytes.Equal(got, want) {
		t.Fatalf("did not receive seamless packets across edge rotation: got ids [%d, %d]", got[1], got[tsPacketSize+1])
	}
	if originHits.Load() < 2 {
		t.Errorf("expected origin re-auth after edge 404, got %d hits", originHits.Load())
	}
	snap := h.Diagnostics().Snapshot()
	if snap.Counters.RelayReconnects < 1 {
		t.Errorf("expected RelayReconnects >= 1, got %d", snap.Counters.RelayReconnects)
	}
}

func TestRelayMPEGTSRecoversFromStall(t *testing.T) {
	var hits atomic.Int32
	pkt1 := makeTSPacket(10)
	pkt2 := makeTSPacket(20)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		rc := http.NewResponseController(w)
		if n == 1 {
			_, _ = w.Write(pkt1)
			_ = rc.Flush()
			// Stall until client disconnects.
			<-r.Context().Done()
			return
		}
		// Second connection sends unaligned prefix + aligned TS packet.
		_, _ = w.Write(append([]byte{0x00, 0x01}, append(pkt2, pkt2...)...))
		_ = rc.Flush()
	}))
	defer upstream.Close()

	s := newSealer(t)
	h := NewHandler(s, upstream.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	relay := NewRelayHandler(h, 1)
	relay.stallTimeout = 120 * time.Millisecond
	relay.reconnectDelays = []time.Duration{10 * time.Millisecond}

	root := http.NewServeMux()
	root.Handle("GET /live/{token}", relay)
	srv := httptest.NewServer(root)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+s.SealLiveURL(upstream.URL+"/channel.ts"), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	got := make([]byte, tsPacketSize*2)
	if _, err := io.ReadFull(resp.Body, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	cancel()

	if got[0] != 0x47 || got[1] != 10 || got[tsPacketSize] != 0x47 || got[tsPacketSize+1] != 20 {
		t.Fatalf("unexpected packets after stall recovery: [%#x %d] [%#x %d]", got[0], got[1], got[tsPacketSize], got[tsPacketSize+1])
	}
	if h.Diagnostics().Snapshot().Counters.RelayStalls < 1 {
		t.Errorf("expected RelayStalls >= 1")
	}
}
