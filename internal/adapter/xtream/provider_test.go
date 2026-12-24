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
			_, _ = w.Write([]byte(`[{"category_id":1,"category_name":"Esportes"},{"category_id":"2","category_name":"Filmes"}]`))
		case "get_live_streams":
			_, _ = w.Write([]byte(`[{"stream_id":10,"name":"Canal A","stream_icon":"http://i/a.png","category_id":"1"}]`))
		case "get_vod_streams":
			_, _ = w.Write([]byte(`[{"stream_id":"20","name":"Filme B","container_extension":"mkv","category_id":"2"}]`))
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
	if _, err := p.Stream(context.Background(), domain.Live, "../x"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("path traversal id accepted: %v", err)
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
}
