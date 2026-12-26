package service

import (
	"context"
	"errors"
	"testing"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

type fakeTVStore struct {
	data map[string]domain.TV
}

func (f *fakeTVStore) List(context.Context) ([]domain.TV, error) {
	out := make([]domain.TV, 0, len(f.data))
	for _, tv := range f.data {
		out = append(out, tv)
	}
	return out, nil
}
func (f *fakeTVStore) Get(_ context.Context, id string) (domain.TV, error) {
	tv, ok := f.data[id]
	if !ok {
		return domain.TV{}, domain.ErrNotFound
	}
	return tv, nil
}
func (f *fakeTVStore) Save(_ context.Context, tv domain.TV) error { f.data[tv.ID] = tv; return nil }
func (f *fakeTVStore) Delete(_ context.Context, id string) error {
	if _, ok := f.data[id]; !ok {
		return domain.ErrNotFound
	}
	delete(f.data, id)
	return nil
}

type fakeTVCtrl struct {
	tv        domain.TV
	status    domain.TVStatus
	lastURL   string
	lastTitle string
	lastMime  string
	lastVol   int
	lastMute  bool
}

func (f *fakeTVCtrl) Discover(context.Context, string) ([]domain.TV, error) {
	return []domain.TV{f.tv}, nil
}
func (f *fakeTVCtrl) Inspect(context.Context, string) (domain.TV, error) { return f.tv, nil }
func (f *fakeTVCtrl) Play(_ context.Context, _ domain.TV, streamURL, title, mime string) error {
	f.lastURL, f.lastTitle, f.lastMime = streamURL, title, mime
	return nil
}
func (f *fakeTVCtrl) Pause(context.Context, domain.TV) error  { return nil }
func (f *fakeTVCtrl) Resume(context.Context, domain.TV) error { return nil }
func (f *fakeTVCtrl) Stop(context.Context, domain.TV) error   { return nil }
func (f *fakeTVCtrl) Status(context.Context, domain.TV) (domain.TVStatus, error) {
	return f.status, nil
}
func (f *fakeTVCtrl) SetVolume(_ context.Context, _ domain.TV, vol int) error {
	f.lastVol = vol
	return nil
}
func (f *fakeTVCtrl) SetMute(_ context.Context, _ domain.TV, muted bool) error {
	f.lastMute = muted
	return nil
}

type stubSealer struct{}

func (stubSealer) SealURL(string) string     { return "/stream/tok123" }
func (stubSealer) SealLiveURL(string) string { return "/live/tok123" }

type stubProviderFactory struct{ streamURL string }

func (f stubProviderFactory) New(domain.Playlist) (domain.Provider, error) {
	return stubProvider(f), nil
}

type stubProvider struct{ streamURL string }

func (stubProvider) Categories(context.Context, domain.ContentKind) ([]domain.Category, error) {
	return nil, nil
}
func (stubProvider) Items(context.Context, domain.ContentKind, string) ([]domain.Item, error) {
	return nil, nil
}
func (p stubProvider) Stream(context.Context, domain.ContentKind, string) (domain.Stream, error) {
	return domain.Stream{URL: p.streamURL}, nil
}

func TestCastServicePlayAndVolume(t *testing.T) {
	plStore := &memStore{data: map[string]domain.Playlist{}}
	pl := domain.Playlist{ID: "p1", Name: "Br", Kind: domain.KindXtream, Host: "http://panel.test", Username: "u", Password: "p"}
	_ = plStore.Save(context.Background(), pl)
	media := New(plStore, stubProviderFactory{streamURL: "http://panel.test/live/u/p/1.m3u8"})

	tv := domain.TV{ID: "tv1", Name: "Quarto 1 tv", Host: "192.168.1.12", AVTransportURL: "http://192.168.1.12:9197/upnp/control/AVTransport1"}
	ctrl := &fakeTVCtrl{tv: tv, status: domain.TVStatus{State: "PLAYING", Volume: 20}}
	cast := NewCastService(&fakeTVStore{data: map[string]domain.TV{}}, ctrl, media, stubSealer{})
	ctx := context.Background()

	if _, err := cast.Add(ctx, "192.168.1.12"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	// Rejects localhost when no public URL is set.
	if _, err := cast.Play(ctx, "tv1", CastInput{
		PlaylistID: "p1", Kind: domain.Live, ItemID: "1", Title: "AMC 4K", BaseURL: "http://localhost:8088",
	}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for localhost, got %v", err)
	}

	if _, err := cast.Play(ctx, "tv1", CastInput{
		PlaylistID: "p1", Kind: domain.Live, ItemID: "1", Title: "AMC 4K", BaseURL: "http://192.168.1.17:8088/",
	}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if ctrl.lastURL != "http://192.168.1.17:8088/stream/tok123" || ctrl.lastMime != "application/vnd.apple.mpegurl" {
		t.Errorf("sent url=%q mime=%q", ctrl.lastURL, ctrl.lastMime)
	}

	vol, err := cast.SetVolume(ctx, "tv1", nil, 5)
	if err != nil || vol != 25 || ctrl.lastVol != 25 {
		t.Errorf("delta volume = %d, %v (ctrl=%d)", vol, err, ctrl.lastVol)
	}

	// With live relay enabled, live channels use /live/ + MPEG-TS while movies stay on /stream/.
	cast.SetLiveRelay(true)
	if _, err := cast.Play(ctx, "tv1", CastInput{
		PlaylistID: "p1", Kind: domain.Live, ItemID: "1", Title: "AMC 4K", BaseURL: "http://192.168.1.17:8088",
	}); err != nil {
		t.Fatalf("Play with live relay: %v", err)
	}
	if ctrl.lastURL != "http://192.168.1.17:8088/live/tok123" || ctrl.lastMime != "video/vnd.dlna.mpeg-tts" {
		t.Errorf("live relay sent url=%q mime=%q", ctrl.lastURL, ctrl.lastMime)
	}
	if _, err := cast.Play(ctx, "tv1", CastInput{
		PlaylistID: "p1", Kind: domain.Movie, ItemID: "42.mp4", Title: "Movie", BaseURL: "http://192.168.1.17:8088",
	}); err != nil {
		t.Fatalf("Play movie with live relay: %v", err)
	}
	if ctrl.lastURL != "http://192.168.1.17:8088/stream/tok123" || ctrl.lastMime != "video/mp4" {
		t.Errorf("movie sent url=%q mime=%q", ctrl.lastURL, ctrl.lastMime)
	}
	if _, err := cast.Play(ctx, "tv1", CastInput{
		PlaylistID: "p1", Kind: domain.Series, ItemID: "101.mkv", Title: "S01E01", BaseURL: "http://192.168.1.17:8088",
	}); err != nil {
		t.Fatalf("Play series episode with live relay: %v", err)
	}
	if ctrl.lastURL != "http://192.168.1.17:8088/stream/tok123" || ctrl.lastMime != "video/x-mkv" {
		t.Errorf("series sent url=%q mime=%q", ctrl.lastURL, ctrl.lastMime)
	}

	// M3U series episode: opaque hash ItemID without extension infers MIME from upstream URL.
	m3uMedia := New(plStore, stubProviderFactory{streamURL: "http://cdn.test/series/u/p/ep1.mkv"})
	m3uCast := NewCastService(&fakeTVStore{data: map[string]domain.TV{"tv1": tv}}, ctrl, m3uMedia, stubSealer{})
	m3uCast.SetLiveRelay(true)
	if _, err := m3uCast.Play(ctx, "tv1", CastInput{
		PlaylistID: "p1", Kind: domain.Series, ItemID: "a1b2c3d4e5f60708", Title: "Ep 1", BaseURL: "http://192.168.1.17:8088",
	}); err != nil {
		t.Fatalf("Play M3U series episode: %v", err)
	}
	if ctrl.lastURL != "http://192.168.1.17:8088/stream/tok123" || ctrl.lastMime != "video/x-mkv" {
		t.Errorf("M3U series sent url=%q mime=%q", ctrl.lastURL, ctrl.lastMime)
	}
}
