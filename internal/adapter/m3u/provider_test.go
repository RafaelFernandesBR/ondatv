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

func TestProviderSeriesGroupingAndPlayback(t *testing.T) {
	m3uBody := strings.Join([]string{
		"#EXTM3U",
		`#EXTINF:-1 group-title="SERIES | DRAMA",the rainmaker S02E02`,
		"http://cdn.test/series/u/p/202.mp4",
		`#EXTINF:-1 tvg-logo="http://img/r1.jpg" group-title="SERIES | DRAMA",The Rainmaker S01E02 - Segundo`,
		"http://cdn.test/series/u/p/102.mp4",
		`#EXTINF:-1 tvg-logo="http://img/r1.jpg" group-title="SERIES | DRAMA",The Rainmaker S01E01 - Piloto`,
		"http://cdn.test/series/u/p/101.mp4",
		`#EXTINF:-1 tvg-logo="http://img/s0.jpg" group-title="SERIES | DRAMA",The Rainmaker S00E01 - Making Of`,
		"http://cdn.test/series/u/p/001.mp4",
		`#EXTINF:-1 tvg-logo="http://img/sp.jpg" group-title="SERIES | DRAMA",Especial Unico`,
		"http://cdn.test/series/u/p/999.mkv",
	}, "\n") + "\n"

	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(m3uBody)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	p := NewProvider(domain.Playlist{
		ID:   "pl_series",
		Name: "Lista M3U",
		Kind: domain.KindM3U,
		URL:  "http://provider.test/list.m3u",
	}, client, t.TempDir())

	ctx := context.Background()
	cats, err := p.Categories(ctx, domain.Series)
	if err != nil || len(cats) != 1 || cats[0].Name != "SERIES | DRAMA" {
		t.Fatalf("series cats = %+v, err = %v", cats, err)
	}

	items, err := p.Items(ctx, domain.Series, "SERIES | DRAMA")
	if err != nil || len(items) != 2 {
		t.Fatalf("grouped series items = %+v, err = %v", items, err)
	}
	// Case-insensitive grouping must merge "the rainmaker" and "The Rainmaker" and pick up logo from later episode.
	if items[0].Logo != "http://img/r1.jpg" || items[1].Name != "Especial Unico" {
		t.Fatalf("unexpected series items: %+v", items)
	}

	details, err := p.SeriesInfo(ctx, items[0].ID)
	if err != nil {
		t.Fatalf("SeriesInfo: %v", err)
	}
	if len(details.Seasons) != 3 || details.Seasons[0].Number != 0 || details.Seasons[0].Name != "Especiais" {
		t.Fatalf("details seasons = %+v", details.Seasons)
	}
	if details.Seasons[1].Number != 1 || len(details.Seasons[1].Episodes) != 2 {
		t.Fatalf("season 1 = %+v", details.Seasons[1])
	}
	if details.Seasons[1].Episodes[0].Number != 1 || details.Seasons[1].Episodes[0].Title != "Piloto" {
		t.Errorf("s1 ep0 = %+v", details.Seasons[1].Episodes[0])
	}
	if details.Seasons[1].Episodes[1].Number != 2 || details.Seasons[1].Episodes[1].Title != "Segundo" {
		t.Errorf("s1 ep1 = %+v", details.Seasons[1].Episodes[1])
	}

	st, err := p.Stream(ctx, domain.Series, details.Seasons[1].Episodes[0].ID)
	if err != nil || st.URL != "http://cdn.test/series/u/p/101.mp4" {
		t.Fatalf("Stream(episode) = %+v, err = %v", st, err)
	}

	if _, err := p.SeriesInfo(ctx, "unknown"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown series err = %v, want ErrNotFound", err)
	}
	for _, bad := range []string{"", "../bad", "%2e%2e%2f", "bad/id"} {
		if _, err := p.SeriesInfo(ctx, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("SeriesInfo(%q) err = %v, want ErrInvalid", bad, err)
		}
		if _, err := p.Stream(ctx, domain.Series, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("Stream(%q) err = %v, want ErrInvalid", bad, err)
		}
	}

	// Malformed playlist URL triggers NewRequestWithContext error: must redact credentials.
	badPL := NewProvider(domain.Playlist{
		ID:   "pl_bad",
		Name: "Bad",
		Kind: domain.KindM3U,
		URL:  "http://bad host\x7f/list.m3u?password=topsecret",
	}, client, t.TempDir())
	if err := badPL.Refresh(ctx); !errors.Is(err, domain.ErrInvalid) || strings.Contains(err.Error(), "topsecret") {
		t.Errorf("bad URL refresh err = %v (must be ErrInvalid without secret)", err)
	}
}
