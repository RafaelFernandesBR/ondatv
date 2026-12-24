package m3u

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderRefreshBypassesCacheAndPreservesOldFileOnError(t *testing.T) {
	var body atomic.Value
	var status atomic.Int32
	var hits atomic.Int32
	body.Store("#EXTM3U\n#EXTINF:-1 group-title=\"News\",Canal Um\nhttp://stream.test/1.m3u8\n")
	status.Store(http.StatusOK)

	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			hits.Add(1)
			code := int(status.Load())
			return &http.Response{
				StatusCode: code,
				Body:       io.NopCloser(strings.NewReader(body.Load().(string))),
				Header:     make(http.Header),
			}, nil
		}),
	}

	p := NewProvider(domain.Playlist{
		ID:   "pl1",
		Name: "Lista",
		Kind: domain.KindM3U,
		URL:  "http://provider.test/list.m3u",
	}, client, t.TempDir())

	ctx := context.Background()
	items, err := p.Items(ctx, domain.Live, "")
	if err != nil || len(items) != 1 || items[0].Name != "Canal Um" {
		t.Fatalf("initial items = %+v, err = %v", items, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", hits.Load())
	}

	// Upstream changes, but normal Items() still reads the fresh cache.
	body.Store("#EXTM3U\n#EXTINF:-1 group-title=\"News\",Canal Dois\nhttp://stream.test/2.m3u8\n")
	items, err = p.Items(ctx, domain.Live, "")
	if err != nil || len(items) != 1 || items[0].Name != "Canal Um" || hits.Load() != 1 {
		t.Fatalf("cached items = %+v, hits = %d, err = %v", items, hits.Load(), err)
	}

	// Refresh forces a new download immediately.
	if err := p.Refresh(ctx); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits after refresh = %d, want 2", hits.Load())
	}
	items, err = p.Items(ctx, domain.Live, "")
	if err != nil || len(items) != 1 || items[0].Name != "Canal Dois" {
		t.Fatalf("items after refresh = %+v, err = %v", items, err)
	}

	// If a subsequent refresh fails upstream, the previously cached file remains usable.
	status.Store(http.StatusBadGateway)
	if err := p.Refresh(ctx); !errors.Is(err, domain.ErrUpstream) {
		t.Fatalf("failed refresh err = %v, want ErrUpstream", err)
	}
	items, err = p.Items(ctx, domain.Live, "")
	if err != nil || len(items) != 1 || items[0].Name != "Canal Dois" {
		t.Fatalf("items after failed refresh = %+v, err = %v", items, err)
	}
}
