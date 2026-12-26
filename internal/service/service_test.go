package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

type memStore struct{ data map[string]domain.Playlist }

func (m *memStore) List(context.Context) ([]domain.Playlist, error) {
	out := make([]domain.Playlist, 0, len(m.data))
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
func (m *memStore) Delete(_ context.Context, id string) error {
	if _, ok := m.data[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.data, id)
	return nil
}

type fakeProvider struct {
	items     []domain.Item
	series    map[string]domain.SeriesDetails
	refreshed *int
}

func (f fakeProvider) Categories(context.Context, domain.ContentKind) ([]domain.Category, error) {
	return nil, nil
}
func (f fakeProvider) Items(context.Context, domain.ContentKind, string) ([]domain.Item, error) {
	return append([]domain.Item(nil), f.items...), nil
}
func (f fakeProvider) Stream(_ context.Context, _ domain.ContentKind, id string) (domain.Stream, error) {
	return domain.Stream{URL: "http://up/" + id}, nil
}
func (f fakeProvider) SeriesInfo(_ context.Context, id string) (domain.SeriesDetails, error) {
	if d, ok := f.series[id]; ok {
		return d, nil
	}
	return domain.SeriesDetails{}, domain.ErrNotFound
}
func (f fakeProvider) Refresh(context.Context) error {
	if f.refreshed != nil {
		*f.refreshed++
	}
	return nil
}

type fakeFactory struct{ p fakeProvider }

func (f fakeFactory) New(domain.Playlist) (domain.Provider, error) { return f.p, nil }

func newService(items ...domain.Item) *Service {
	return New(&memStore{data: map[string]domain.Playlist{}}, fakeFactory{fakeProvider{items: items}})
}

func TestCreateDetectsXtreamFromGetPHP(t *testing.T) {
	s := newService()
	p, err := s.Create(context.Background(), PlaylistInput{
		Name: "x", URL: "http://example.test:8080/get.php?username=u&password=p&type=m3u",
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != domain.KindXtream || p.Host != "http://example.test:8080" || p.Username != "u" || p.Password != "p" || p.URL != "" {
		t.Errorf("playlist = %+v", p)
	}
}

func TestCreateValidation(t *testing.T) {
	tests := map[string]PlaylistInput{
		"no name":         {URL: "http://a/list.m3u"},
		"bad url":         {Name: "x", Kind: domain.KindM3U, URL: "ftp://a/list.m3u"},
		"xtream no creds": {Name: "x", Kind: domain.KindXtream, Host: "http://a"},
	}
	for name, in := range tests {
		if _, err := newService().Create(context.Background(), in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestUpdateKeepsStoredPassword(t *testing.T) {
	s := newService()
	ctx := context.Background()
	p, _ := s.Create(ctx, PlaylistInput{Name: "x", Kind: domain.KindXtream, Host: "http://a", Username: "u", Password: "secret"})
	up, err := s.Update(ctx, p.ID, PlaylistInput{Name: "renamed", Kind: domain.KindXtream, Host: "http://a", Username: "u"})
	if err != nil || up.Password != "secret" || up.Name != "renamed" {
		t.Errorf("update = %+v, %v", up, err)
	}
}

func TestItemsPaginationAndSearch(t *testing.T) {
	var items []domain.Item
	for i := 0; i < 120; i++ {
		items = append(items, domain.Item{ID: fmt.Sprint(i), Name: fmt.Sprintf("Canal %03d", i)})
	}
	s := newService(items...)
	ctx := context.Background()
	p, _ := s.Create(ctx, PlaylistInput{Name: "x", URL: "http://a/list.m3u"})

	page, err := s.Items(ctx, p.ID, ItemsQuery{Kind: domain.Live, CategoryID: "c", Limit: 50})
	if err != nil || len(page.Items) != 50 || page.Total != 120 || !page.HasMore {
		t.Fatalf("page 1 = %d items total %d more %v err %v", len(page.Items), page.Total, page.HasMore, err)
	}
	page, _ = s.Items(ctx, p.ID, ItemsQuery{Kind: domain.Live, CategoryID: "c", Offset: 100, Limit: 50})
	if len(page.Items) != 20 || page.HasMore {
		t.Errorf("last page = %d items, more=%v", len(page.Items), page.HasMore)
	}
	page, _ = s.Items(ctx, p.ID, ItemsQuery{Kind: domain.Live, Search: "canal 007"})
	if page.Total != 1 || page.Items[0].ID != "7" {
		t.Errorf("search result = %+v", page)
	}
	if _, err := s.Items(ctx, p.ID, ItemsQuery{Kind: domain.Live}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unbounded listing allowed: %v", err)
	}
	if _, err := s.Items(ctx, "missing", ItemsQuery{Kind: domain.Live, CategoryID: "c"}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing playlist err = %v", err)
	}
}

func TestRefreshCallsProviderAndChecksMissing(t *testing.T) {
	refreshed := 0
	s := New(&memStore{data: map[string]domain.Playlist{}}, fakeFactory{fakeProvider{refreshed: &refreshed}})
	ctx := context.Background()
	p, err := s.Create(ctx, PlaylistInput{Name: "x", URL: "http://a/list.m3u"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Refresh(ctx, p.ID); err != nil {
		t.Fatalf("Refresh err = %v", err)
	}
	if refreshed != 1 {
		t.Errorf("refreshed = %d, want 1", refreshed)
	}
	if err := s.Refresh(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing refresh err = %v, want ErrNotFound", err)
	}
}

type bareProvider struct{}

func (bareProvider) Categories(context.Context, domain.ContentKind) ([]domain.Category, error) {
	return nil, nil
}
func (bareProvider) Items(context.Context, domain.ContentKind, string) ([]domain.Item, error) {
	return nil, nil
}
func (bareProvider) Stream(context.Context, domain.ContentKind, string) (domain.Stream, error) {
	return domain.Stream{}, nil
}

type bareFactory struct{}

func (bareFactory) New(domain.Playlist) (domain.Provider, error) { return bareProvider{}, nil }

func TestSeriesInfoDelegatesAndValidates(t *testing.T) {
	want := domain.SeriesDetails{
		ID:   "42",
		Name: "Serie Teste",
		Seasons: []domain.Season{
			{Number: 1, Name: "Temporada 1", Episodes: []domain.Episode{{ID: "101.mp4", Number: 1, Season: 1, Title: "Ep 1"}}},
		},
	}
	s := New(&memStore{data: map[string]domain.Playlist{}}, fakeFactory{fakeProvider{
		items:  []domain.Item{{ID: "42", Name: "Serie Teste", Kind: domain.Series}},
		series: map[string]domain.SeriesDetails{"42": want},
	}})
	ctx := context.Background()
	p, err := s.Create(ctx, PlaylistInput{Name: "x", URL: "http://a/list.m3u"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Categories(ctx, p.ID, domain.Series); err != nil {
		t.Fatalf("Categories(Series): %v", err)
	}
	page, err := s.Items(ctx, p.ID, ItemsQuery{Kind: domain.Series, Search: "serie"})
	if err != nil || page.Total != 1 {
		t.Fatalf("Items(Series) = %+v, err = %v", page, err)
	}
	got, err := s.SeriesInfo(ctx, p.ID, "42")
	if err != nil || got.Name != "Serie Teste" || len(got.Seasons) != 1 {
		t.Fatalf("SeriesInfo = %+v, err = %v", got, err)
	}
	st, err := s.Play(ctx, p.ID, domain.Series, "101.mp4")
	if err != nil || st.URL != "http://up/101.mp4" {
		t.Fatalf("Play(Series) = %+v, err = %v", st, err)
	}
	for _, bad := range []string{"  ", "../bad", "%2e%2e%2f", "a/b"} {
		if _, err := s.SeriesInfo(ctx, p.ID, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("SeriesInfo(%q) err = %v, want ErrInvalid", bad, err)
		}
		if _, err := s.Play(ctx, p.ID, domain.Series, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("Play(%q) err = %v, want ErrInvalid", bad, err)
		}
	}
	if _, err := s.SeriesInfo(ctx, p.ID, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing series err = %v, want ErrNotFound", err)
	}
	if _, err := s.SeriesInfo(ctx, "missing", "42"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing playlist err = %v, want ErrNotFound", err)
	}

	// Provider without SeriesProvider implementation must return ErrInvalid.
	bare := New(&memStore{data: map[string]domain.Playlist{}}, bareFactory{})
	bp, _ := bare.Create(ctx, PlaylistInput{Name: "b", URL: "http://a/list.m3u"})
	if _, err := bare.SeriesInfo(ctx, bp.ID, "42"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unsupported SeriesProvider err = %v, want ErrInvalid", err)
	}
}
