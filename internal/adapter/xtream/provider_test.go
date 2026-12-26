package xtream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

func newPanel(t *testing.T) *Provider {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("username") != "u" || q.Get("password") != "p" {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		switch q.Get("action") {
		case "get_live_categories":
			// category_id as number and as string, both seen in the wild
			_, _ = w.Write([]byte(`[{"category_id":1,"category_name":"Noticias"},{"category_id":"2","category_name":"Filmes"}]`))
		case "get_live_streams":
			_, _ = w.Write([]byte(`[{"stream_id":10,"name":"Canal A","stream_icon":"http://i/a.png","category_id":"1"}]`))
		case "get_vod_streams":
			_, _ = w.Write([]byte(`[{"stream_id":"20","name":"Filme B","container_extension":"mkv","category_id":"2"}]`))
		case "get_series_categories":
			_, _ = w.Write([]byte(`[{"category_id":"30","category_name":"Series | Drama"}]`))
		case "get_series":
			_, _ = w.Write([]byte(`[
				{"series_id":100,"name":"Serie Alfa","cover":"http://i/alfa.jpg","category_id":"30"},
				{"series_id":"101","name":"","title":1899,"stream_icon":"http://i/beta.jpg","cover":"","category_id":"30"},
				{"series_id":"","name":"Broken"},
				{"series_id":"../evil","name":"BadID"}
			]`))
		case "get_series_info":
			switch q.Get("series_id") {
			case "100":
				// Includes empty season 0 in seasons[], mixed int/string episode_num, mkv/mp4/empty ext, out-of-order episodes.
				_, _ = w.Write([]byte(`{
					"seasons": [
						{"season_number": 0, "name": "Especiais", "cover": "http://i/s0.jpg"},
						{"season_number": "1", "name": "Arco Inicial", "overview": "Comeco", "cover": "http://i/s1.jpg"},
						{"season_number": 2, "name": "", "cover_big": "http://i/s2.jpg"}
					],
					"info": {
						"name": "Serie Alfa",
						"cover": "http://i/alfa.jpg",
						"plot": "Sinopse da serie.",
						"genre": "Drama",
						"release_date": "2025-07-10",
						"rating": 8.4
					},
					"episodes": {
						"2": [
							{"id": 9003, "episode_num": 1, "season": 2, "title": "Volta", "container_extension": "MKV", "info": []}
						],
						"1": [
							{"id": "9002", "episode_num": "2", "season": "1", "title": "", "container_extension": "", "info": {"name": "Segundo", "description": "Desc 2", "duration": "00:45:00", "cover_big": "http://i/e2.jpg"}},
							{"id": "9001", "episode_num": 1, "season": 1, "title": "Piloto", "container_extension": "mp4", "info": {"plot": "Desc 1", "duration": "00:42:10", "movie_image": "http://i/e1.jpg"}},
							{"id": "../bad", "episode_num": 3, "season": 1, "title": "Malicioso", "container_extension": "mp4", "info": {}}
						]
					}
				}`))
			case "php_empty":
				// PHP json_encode([]) quirks: info/seasons/episodes all as [].
				_, _ = w.Write([]byte(`{"seasons": [], "info": [], "episodes": []}`))
			case "php_nested":
				// PHP 0-indexed nested arrays for episodes and object map for seasons.
				_, _ = w.Write([]byte(`{
					"seasons": {"1": {"name": "Temp Um"}},
					"info": {"title": "Nested Show"},
					"episodes": [
						[{"id": "501", "episode_num": 1, "season": 1, "title": "Ep 1", "container_extension": "mp4", "info": null}]
					]
				}`))
			case "php_obj_of_obj":
				// PHP associative object-of-objects for episodes, numeric/false fields, missing title/ep_num, empty info.
				_, _ = w.Write([]byte(`{
					"seasons": null,
					"info": {"name": 1899, "plot": false, "rating": false, "cover": []},
					"episodes": {
						"1": {
							"2": {"id": 702, "episode_num": 0, "season": 1, "title": false, "container_extension": "../bad", "info": {"duration": 45, "plot": false}},
							"1": {"id": 701, "episode_num": 1, "season": 1, "title": 1899, "container_extension": "mp4", "info": false}
						}
					}
				}`))
			case "php_flat":
				// Flat array of episodes and empty info: [] -> fallback series name.
				_, _ = w.Write([]byte(`{
					"seasons": null,
					"info": [],
					"episodes": [
						{"id": "801", "episode_num": 1, "season": -1, "title": "Flat Ep", "container_extension": "mp4", "info": null}
					]
				}`))
			case "no_eps":
				_, _ = w.Write([]byte(`{"seasons": null, "info": {"name": "Sem Episodios"}, "episodes": null}`))
			case "missing":
				_, _ = w.Write([]byte(`[]`))
			}
		}
	}))
	t.Cleanup(srv.Close)
	return NewProvider(domain.Playlist{Host: srv.URL, Username: "u", Password: "p"}, srv.Client())
}

func TestCategoriesAndItems(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	cats, err := p.Categories(ctx, domain.Live)
	if err != nil || len(cats) != 2 || cats[0].ID != "1" || cats[1].Name != "Filmes" {
		t.Fatalf("cats = %+v, %v", cats, err)
	}
	live, err := p.Items(ctx, domain.Live, "1")
	if err != nil || len(live) != 1 || live[0].ID != "10" || live[0].Logo == "" {
		t.Fatalf("live = %+v, %v", live, err)
	}
	vod, _ := p.Items(ctx, domain.Movie, "2")
	if len(vod) != 1 || vod[0].ID != "20.mkv" {
		t.Errorf("vod = %+v", vod)
	}
	scats, err := p.Categories(ctx, domain.Series)
	if err != nil || len(scats) != 1 || scats[0].ID != "30" {
		t.Fatalf("series cats = %+v, %v", scats, err)
	}
	series, err := p.Items(ctx, domain.Series, "30")
	if err != nil || len(series) != 2 || series[0].ID != "100" || series[0].Logo != "http://i/alfa.jpg" || series[1].Name != "1899" || series[1].Logo != "http://i/beta.jpg" {
		t.Fatalf("series items = %+v, %v", series, err)
	}
}

func TestSeriesInfoAndPHPQuirks(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()

	details, err := p.SeriesInfo(ctx, "100")
	if err != nil {
		t.Fatalf("SeriesInfo(100): %v", err)
	}
	if details.Name != "Serie Alfa" || details.ReleaseDate != "2025-07-10" || details.Rating != "8.4" || details.Genre != "Drama" {
		t.Fatalf("metadata = %+v", details)
	}
	// Season 0 had no episodes so it must be omitted; seasons 1 and 2 must be sorted ascending.
	if len(details.Seasons) != 2 || details.Seasons[0].Number != 1 || details.Seasons[1].Number != 2 {
		t.Fatalf("seasons = %+v", details.Seasons)
	}
	s1 := details.Seasons[0]
	if s1.Name != "Arco Inicial" || s1.Overview != "Comeco" || len(s1.Episodes) != 2 {
		t.Fatalf("season 1 = %+v", s1)
	}
	if s1.Episodes[0].ID != "9001.mp4" || s1.Episodes[0].Number != 1 || s1.Episodes[0].Title != "Piloto" || s1.Episodes[0].Duration != "00:42:10" {
		t.Errorf("s1 ep0 = %+v", s1.Episodes[0])
	}
	if s1.Episodes[1].ID != "9002.mp4" || s1.Episodes[1].Number != 2 || s1.Episodes[1].Title != "Segundo" || s1.Episodes[1].Plot != "Desc 2" {
		t.Errorf("s1 ep1 = %+v", s1.Episodes[1])
	}
	s2 := details.Seasons[1]
	if s2.Name != "Temporada 2" || len(s2.Episodes) != 1 || s2.Episodes[0].ID != "9003.mkv" {
		t.Errorf("season 2 = %+v", s2)
	}

	nested, err := p.SeriesInfo(ctx, "php_nested")
	if err != nil || nested.Name != "Nested Show" || len(nested.Seasons) != 1 || nested.Seasons[0].Name != "Temp Um" || len(nested.Seasons[0].Episodes) != 1 {
		t.Fatalf("php_nested = %+v, %v", nested, err)
	}

	objOfObj, err := p.SeriesInfo(ctx, "php_obj_of_obj")
	if err != nil {
		t.Fatalf("php_obj_of_obj: %v", err)
	}
	if objOfObj.Name != "1899" || objOfObj.Plot != "" || objOfObj.Rating != "" || objOfObj.Logo != "" {
		t.Fatalf("php_obj_of_obj meta = %+v", objOfObj)
	}
	if len(objOfObj.Seasons) != 1 || len(objOfObj.Seasons[0].Episodes) != 2 {
		t.Fatalf("php_obj_of_obj seasons = %+v", objOfObj.Seasons)
	}
	if objOfObj.Seasons[0].Episodes[0].Title != "1899" || objOfObj.Seasons[0].Episodes[1].ID != "702.mp4" || objOfObj.Seasons[0].Episodes[1].Title == "" || objOfObj.Seasons[0].Episodes[1].Duration != "45" {
		t.Errorf("php_obj_of_obj eps = %+v", objOfObj.Seasons[0].Episodes)
	}

	flat, err := p.SeriesInfo(ctx, "php_flat")
	if err != nil || flat.Name != "Série php_flat" || len(flat.Seasons) != 1 || flat.Seasons[0].Number != 1 || flat.Seasons[0].Name != "Temporada 1" {
		t.Fatalf("php_flat = %+v, %v", flat, err)
	}

	noEps, err := p.SeriesInfo(ctx, "no_eps")
	if err != nil || noEps.Name != "Sem Episodios" || len(noEps.Seasons) != 0 {
		t.Fatalf("no_eps = %+v, %v", noEps, err)
	}

	if _, err := p.SeriesInfo(ctx, "php_empty"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("php_empty err = %v, want ErrNotFound", err)
	}
	if _, err := p.SeriesInfo(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing err = %v, want ErrNotFound", err)
	}
	for _, bad := range []string{"", ".", "..", "../100", "100?x=1", "%2e%2e%2f", "100%2f1", "100\r\n", "100 200", "-bad"} {
		if _, err := p.SeriesInfo(ctx, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("SeriesInfo(%q) err = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestStreamURLs(t *testing.T) {
	p := NewProvider(domain.Playlist{Host: "http://h:80", Username: "u", Password: "p w"}, nil)
	live, _ := p.Stream(context.Background(), domain.Live, "10")
	if live.URL != "http://h:80/live/u/p%20w/10.m3u8" {
		t.Errorf("live url = %q", live.URL)
	}
	movie, _ := p.Stream(context.Background(), domain.Movie, "20.mkv")
	if movie.URL != "http://h:80/movie/u/p%20w/20.mkv" {
		t.Errorf("movie url = %q", movie.URL)
	}
	ep, err := p.Stream(context.Background(), domain.Series, "334653.mp4")
	if err != nil || ep.URL != "http://h:80/series/u/p%20w/334653.mp4" {
		t.Errorf("series url = %q, err = %v", ep.URL, err)
	}
	for _, bad := range []string{"", ".", "..", "../x", "a..b", "a/b", "%2e%2e%2f", "a%2fb", "a\r\nb", "a b", "a@b", "\x00"} {
		if _, err := p.Stream(context.Background(), domain.Series, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("bad id %q accepted: %v", bad, err)
		}
	}
}

func TestUpstreamErrorDoesNotLeakPassword(t *testing.T) {
	p := NewProvider(domain.Playlist{Host: "http://127.0.0.1:1", Username: "u", Password: "topsecret"}, http.DefaultClient)
	_, err := p.Categories(context.Background(), domain.Live)
	if !errors.Is(err, domain.ErrUpstream) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Errorf("error leaks password: %v", err)
	}

	// Malformed host triggers http.NewRequestWithContext error: must still redact password.
	badHost := NewProvider(domain.Playlist{Host: "http://bad host\x7f", Username: "u", Password: "topsecret"}, http.DefaultClient)
	_, err = badHost.SeriesInfo(context.Background(), "100")
	if !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("bad host err = %v, want ErrInvalid", err)
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Errorf("NewRequestWithContext error leaks password: %v", err)
	}
}
