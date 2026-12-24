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
		"http://h/series/u/p/1.mkv": domain.Series,
		"http://h/live/u/p/1.ts":    domain.Live,
		"http://h/anything":         domain.Live,
	}
	for url, want := range tests {
		if got := Classify(Entry{URL: url}); got != want {
			t.Errorf("Classify(%q) = %q, want %q", url, got, want)
		}
	}
}
