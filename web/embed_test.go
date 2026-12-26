package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedMultiPageAssets(t *testing.T) {
	expected := []string{
		"index.html",
		"series.html",
		"player.html",
		"lists.html",
		"settings.html",
		"style.css",
		"common.js",
		"catalog.js",
		"series.js",
		"player.js",
		"lists.js",
		"settings.js",
		"hls.min.js",
	}
	for _, name := range expected {
		data, err := fs.ReadFile(FS, name)
		if err != nil {
			t.Fatalf("expected embedded file %q: %v", name, err)
		}
		if len(data) == 0 {
			t.Errorf("embedded file %q is empty", name)
		}
	}

	if _, err := fs.Stat(FS, "app.js"); err == nil {
		t.Errorf("legacy app.js should no longer be embedded")
	}
}

func TestPagesSeparationAndPlayerExclusivity(t *testing.T) {
	indexHTML, err := fs.ReadFile(FS, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	indexStr := string(indexHTML)
	if !strings.Contains(indexStr, `value="series"`) {
		t.Errorf("index.html missing series content kind radio")
	}
	if strings.Contains(indexStr, "<video") {
		t.Errorf("index.html should not contain <video> player")
	}
	if strings.Contains(indexStr, "tv-controls") || strings.Contains(indexStr, "tv-target") {
		t.Errorf("index.html should not contain TV selection or controls")
	}
	if strings.Contains(indexStr, "playlist-form") {
		t.Errorf("index.html should not contain playlist creation form")
	}

	seriesHTML, err := fs.ReadFile(FS, "series.html")
	if err != nil {
		t.Fatal(err)
	}
	seriesStr := string(seriesHTML)
	if strings.Contains(seriesStr, "<video") {
		t.Errorf("series.html should not contain <video> player")
	}
	if strings.Contains(seriesStr, "tv-controls") || strings.Contains(seriesStr, "tv-target") {
		t.Errorf("series.html should not contain TV selection or controls")
	}
	if strings.Contains(seriesStr, "playlist-form") {
		t.Errorf("series.html should not contain playlist creation form")
	}
	for _, id := range []string{`id="back-link"`, `id="series-title"`, `id="season"`, `id="episodes"`} {
		if !strings.Contains(seriesStr, id) {
			t.Errorf("series.html missing %s", id)
		}
	}

	playerHTML, err := fs.ReadFile(FS, "player.html")
	if err != nil {
		t.Fatal(err)
	}
	playerStr := string(playerHTML)
	if strings.Contains(playerStr, "send-tv-btn") {
		t.Errorf("player.html must not contain legacy send-tv-btn")
	}
	for _, id := range []string{`id="tv-target"`, `id="web-player-panel"`, `id="tv-player-panel"`, `id="tv-controls"`, `id="episode-nav"`, `id="prev-ep-link"`, `id="next-ep-link"`} {
		if !strings.Contains(playerStr, id) {
			t.Errorf("player.html missing %s", id)
		}
	}

	for _, jsFile := range []string{"common.js", "catalog.js", "series.js", "player.js"} {
		src, err := fs.ReadFile(FS, jsFile)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "innerHTML") {
			t.Errorf("%s must not use innerHTML", jsFile)
		}
	}

	css, err := fs.ReadFile(FS, "style.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), "[hidden]") {
		t.Errorf("style.css must explicitly enforce [hidden] so flex containers hide properly")
	}
}

func TestFileServerServesAllPages(t *testing.T) {
	h := http.FileServerFS(FS)
	for _, path := range []string{"/", "/series.html", "/player.html", "/lists.html", "/settings.html", "/style.css", "/common.js", "/catalog.js", "/series.js", "/player.js", "/lists.js", "/settings.js"} {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
	}
}
