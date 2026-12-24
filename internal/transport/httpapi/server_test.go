package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
	"github.com/RafaelFernandesBR/ondatv/internal/service"
)

type memStore struct{ data map[string]domain.Playlist }

func (m *memStore) List(context.Context) ([]domain.Playlist, error) {
	out := []domain.Playlist{}
	for _, p := range m.data {
		out = append(out, p)
	}
	return out, nil
}
func (m *memStore) Get(_ context.Context, id string) (domain.Playlist, error) {
	if p, ok := m.data[id]; ok {
		return p, nil
	}
	return domain.Playlist{}, domain.ErrNotFound
}
func (m *memStore) Save(_ context.Context, p domain.Playlist) error { m.data[p.ID] = p; return nil }
func (m *memStore) Delete(context.Context, string) error            { return nil }

type noProviders struct{}

func (noProviders) New(domain.Playlist) (domain.Provider, error) { return nil, domain.ErrInvalid }

type fakeSealer struct{}

func (fakeSealer) SealURL(u string) string { return "/stream/sealed" }

func newHandler(user, pass string) http.Handler {
	return New(Deps{
		Service:  service.New(&memStore{data: map[string]domain.Playlist{}}, noProviders{}),
		Sealer:   fakeSealer{},
		Stream:   http.NotFoundHandler(),
		Web:      fstest.MapFS{"index.html": {Data: []byte("<h1>ui</h1>")}},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		AuthUser: user, AuthPass: pass,
	})
}

func do(h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPlaylistAPINeverReturnsPassword(t *testing.T) {
	h := newHandler("", "")
	rec := do(h, "POST", "/api/playlists", `{"name":"p","url":"http://panel.test:8080/get.php?username=luka&password=hunter2&type=m3u"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body)
	}
	list := do(h, "GET", "/api/playlists", "", nil)
	for _, body := range []string{rec.Body.String(), list.Body.String()} {
		if strings.Contains(body, "hunter2") {
			t.Errorf("response leaks the password: %s", body)
		}
	}
	var got []playlistView
	if err := json.Unmarshal(list.Body.Bytes(), &got); err != nil || len(got) != 1 || !got[0].HasPassword || got[0].Kind != domain.KindXtream {
		t.Errorf("list = %+v, %v", got, err)
	}
}

func TestErrorMapping(t *testing.T) {
	h := newHandler("", "")
	if rec := do(h, "POST", "/api/playlists", `{"name":""}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid input status = %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/playlists", `not json`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad json status = %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/playlists/nope/categories?kind=live", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing playlist status = %d", rec.Code)
	}
}

func TestBasicAuth(t *testing.T) {
	h := newHandler("me", "pw")
	if rec := do(h, "GET", "/api/playlists", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no credentials status = %d", rec.Code)
	}
	if rec := do(h, "GET", "/healthz", "", nil); rec.Code != http.StatusOK {
		t.Errorf("healthz must stay open, got %d", rec.Code)
	}
	if rec := do(h, "GET", "/stream/abc", "", nil); rec.Code == http.StatusUnauthorized {
		t.Errorf("stream tokens must bypass basic auth for DLNA TVs, got 401")
	}
	if rec := do(h, "GET", "/live/abc", "", nil); rec.Code == http.StatusUnauthorized {
		t.Errorf("live relay tokens must bypass basic auth for DLNA TVs, got 401")
	}
	if rec := do(h, "GET", "/api/diagnostics", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("diagnostics must require basic auth, got %d", rec.Code)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.SetBasicAuth("me", "pw")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ui") {
		t.Errorf("authenticated UI = %d %q", rec.Code, rec.Body)
	}
}

type memTVStore struct{ data map[string]domain.TV }

func (m *memTVStore) List(context.Context) ([]domain.TV, error) {
	out := make([]domain.TV, 0, len(m.data))
	for _, tv := range m.data {
		out = append(out, tv)
	}
	return out, nil
}
func (m *memTVStore) Get(_ context.Context, id string) (domain.TV, error) {
	tv, ok := m.data[id]
	if !ok {
		return domain.TV{}, domain.ErrNotFound
	}
	return tv, nil
}
func (m *memTVStore) Save(_ context.Context, tv domain.TV) error { m.data[tv.ID] = tv; return nil }
func (m *memTVStore) Delete(_ context.Context, id string) error {
	if _, ok := m.data[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.data, id)
	return nil
}

type fakeTVCtrl struct {
	tv      domain.TV
	lastURL string
}

func (f *fakeTVCtrl) Discover(context.Context, string) ([]domain.TV, error) {
	return []domain.TV{f.tv}, nil
}
func (f *fakeTVCtrl) Inspect(context.Context, string) (domain.TV, error) { return f.tv, nil }
func (f *fakeTVCtrl) Play(_ context.Context, _ domain.TV, streamURL, _, _ string) error {
	f.lastURL = streamURL
	return nil
}
func (f *fakeTVCtrl) Pause(context.Context, domain.TV) error  { return nil }
func (f *fakeTVCtrl) Resume(context.Context, domain.TV) error { return nil }
func (f *fakeTVCtrl) Stop(context.Context, domain.TV) error   { return nil }
func (f *fakeTVCtrl) Status(context.Context, domain.TV) (domain.TVStatus, error) {
	return domain.TVStatus{State: "PLAYING", Volume: 20}, nil
}
func (f *fakeTVCtrl) SetVolume(context.Context, domain.TV, int) error { return nil }
func (f *fakeTVCtrl) SetMute(context.Context, domain.TV, bool) error  { return nil }

type okProvider struct{}

func (okProvider) New(domain.Playlist) (domain.Provider, error) { return okProv{}, nil }

type okProv struct{}

func (okProv) Categories(context.Context, domain.ContentKind) ([]domain.Category, error) {
	return nil, nil
}
func (okProv) Items(context.Context, domain.ContentKind, string) ([]domain.Item, error) {
	return nil, nil
}
func (okProv) Stream(context.Context, domain.ContentKind, string) (domain.Stream, error) {
	return domain.Stream{URL: "http://panel.test/live/u/p/1.m3u8"}, nil
}

func TestTVEndpoints(t *testing.T) {
	plStore := &memStore{data: map[string]domain.Playlist{
		"p1": {ID: "p1", Name: "Br", Kind: domain.KindXtream, Host: "http://panel.test", Username: "u", Password: "p"},
	}}
	svc := service.New(plStore, okProvider{})
	tv := domain.TV{ID: "tv1", Name: "Quarto 1 tv", Host: "192.168.1.12", AVTransportURL: "http://192.168.1.12:9197/upnp/control/AVTransport1"}
	ctrl := &fakeTVCtrl{tv: tv}
	castSvc := service.NewCastService(&memTVStore{data: map[string]domain.TV{}}, ctrl, svc, fakeSealer{})

	h := New(Deps{
		Service:   svc,
		Cast:      castSvc,
		Sealer:    fakeSealer{},
		Stream:    http.NotFoundHandler(),
		Web:       fstest.MapFS{"index.html": {Data: []byte("<h1>ui</h1>")}},
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		PublicURL: "http://192.168.1.17:8088",
	})

	if rec := do(h, "POST", "/api/tvs", `{"address":"192.168.1.12"}`, nil); rec.Code != http.StatusCreated {
		t.Fatalf("add tv status = %d: %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/tvs/tv1/play", `{"playlistId":"p1","kind":"live","item":"1","title":"AMC 4K"}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("cast play status = %d: %s", rec.Code, rec.Body)
	}
	if ctrl.lastURL != "http://192.168.1.17:8088/stream/sealed" {
		t.Errorf("cast url = %q", ctrl.lastURL)
	}
	if rec := do(h, "GET", "/api/tvs/tv1/status", "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"PLAYING"`) {
		t.Errorf("status = %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/tvs/tv1/stop", "", nil); rec.Code != http.StatusNoContent {
		t.Errorf("stop = %d", rec.Code)
	}
	if rec := do(h, "DELETE", "/api/tvs/tv1", "", nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete tv = %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/playlists/p1/refresh", "", nil); rec.Code != http.StatusNoContent {
		t.Errorf("refresh playlist = %d: %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/playlists/missing/refresh", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("refresh missing playlist = %d", rec.Code)
	}
}

func TestMultiPageStaticRoutes(t *testing.T) {
	h := New(Deps{
		Service: service.New(&memStore{data: map[string]domain.Playlist{}}, noProviders{}),
		Sealer:  fakeSealer{},
		Stream:  http.NotFoundHandler(),
		Web: fstest.MapFS{
			"index.html":    {Data: []byte("<h1>catalogo</h1>")},
			"player.html":   {Data: []byte("<h1>player</h1>")},
			"lists.html":    {Data: []byte("<h1>listas</h1>")},
			"settings.html": {Data: []byte("<h1>configuracoes</h1>")},
		},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/", "catalogo"},
		{"/player.html", "player"},
		{"/lists.html", "listas"},
		{"/settings.html", "configuracoes"},
	} {
		rec := do(h, "GET", tc.path, "", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("GET %s = %d %q, want 200 containing %q", tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
}
