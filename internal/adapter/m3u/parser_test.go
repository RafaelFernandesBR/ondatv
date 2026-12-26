package m3u

import (
	"strings"
	"testing"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

const sample = `#EXTM3U
#EXTINF:-1 tvg-id="a" tvg-logo="http://x/logo.png" group-title="Notícias, BR",Canal Um, HD
http://host/live/u/p/1.ts
#EXTINF:-1 group-title="Filmes",Um Filme
http://host/movie/u/p/2.mkv

#EXTINF:-1,Sem Grupo
http://host/live/u/p/3.ts
`

func TestParse(t *testing.T) {
	var got []Entry
	if err := Parse(strings.NewReader(sample), func(e Entry) bool { got = append(got, e); return true }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d entries, want 3", len(got))
	}
	want := Entry{Name: "HD", URL: "http://host/live/u/p/1.ts", Logo: "http://x/logo.png", Group: "Notícias, BR"}
	// The display name is the text after the last comma, as in most players.
	if got[0] != want {
		t.Errorf("entry 0 = %+v, want %+v", got[0], want)
	}
	if got[2].Group != "" || got[2].Name != "Sem Grupo" {
		t.Errorf("entry 2 = %+v", got[2])
	}
}

func TestParseStopsEarly(t *testing.T) {
	n := 0
	_ = Parse(strings.NewReader(sample), func(Entry) bool { n++; return false })
	if n != 1 {
		t.Errorf("callback ran %d times, want 1", n)
	}
}

func TestClassify(t *testing.T) {
	tests := map[string]domain.ContentKind{
		"http://h/movie/u/p/1.mp4":  domain.Movie,
		"http://h/MOVIE/u/p/1.mp4":  domain.Movie,
		"http://h/series/u/p/1.mkv": domain.Series,
		"http://h/SERIES/u/p/1.mp4": domain.Series,
		"http://h/live/u/p/1.ts":    domain.Live,
		"http://h/anything":         domain.Live,
	}
	for url, want := range tests {
		if got := Classify(Entry{URL: url}); got != want {
			t.Errorf("Classify(%q) = %q, want %q", url, got, want)
		}
	}
}

func TestParseSeriesEntry(t *testing.T) {
	cases := []struct {
		name      string
		group     string
		wantShow  string
		wantS     int
		wantE     int
		wantTitle string
		wantMatch bool
	}{
		{"The Rainmaker S02E03", "SERIES", "The Rainmaker", 2, 3, "The Rainmaker S02E03", true},
		{"Suikoden: The Anime (2026) - S01E01 - Episódio 1", "ANIME", "Suikoden: The Anime (2026)", 1, 1, "Episódio 1", true},
		{"Breaking Bad S01 E05", "DRAMA", "Breaking Bad", 1, 5, "Breaking Bad S01 E05", true},
		{"Novela X T01E10", "NOVELAS", "Novela X", 1, 10, "Novela X T01E10", true},
		{"Lost 1x02 Piloto", "DRAMA", "Lost", 1, 2, "Piloto", true},
		{"S01E04", "Minha Serie", "Minha Serie", 1, 4, "S01E04", true},
		{"Desafio 4x4", "AVENTURA", "Desafio 4x4", 1, 1, "Desafio 4x4", false},
		{"Especial 16x9", "DOCS", "Especial 16x9", 1, 1, "Especial 16x9", false},
		{"Documentario Especial", "DOCS", "Documentario Especial", 1, 1, "Documentario Especial", false},
	}
	for _, tc := range cases {
		got := parseSeriesEntry(tc.name, tc.group)
		if got.SeriesName != tc.wantShow || got.Season != tc.wantS || got.Episode != tc.wantE || got.EpisodeTitle != tc.wantTitle || got.Matched != tc.wantMatch {
			t.Errorf("parseSeriesEntry(%q) = %+v, want show=%q S%dE%d title=%q matched=%v", tc.name, got, tc.wantShow, tc.wantS, tc.wantE, tc.wantTitle, tc.wantMatch)
		}
	}
}
