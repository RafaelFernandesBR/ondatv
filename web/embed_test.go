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
		"player.html",
		"lists.html",
		"settings.html",
		"style.css",
		"common.js",
		"catalog.js",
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
	if strings.Contains(indexStr, "<video") {
		t.Errorf("index.html should not contain <video> player")
	}
	if strings.Contains(indexStr, "tv-controls") || strings.Contains(indexStr, "tv-target") {
		t.Errorf("index.html should not contain TV selection or controls")
	}
	if strings.Contains(indexStr, "playlist-form") {
		t.Errorf("index.html should not contain playlist creation form")
	}

	playerHTML, err := fs.ReadFile(FS, "player.html")
	if err != nil {
		t.Fatal(err)
	}
	playerStr := string(playerHTML)
	if strings.Contains(playerStr, "send-tv-btn") {
		t.Errorf("player.html must not contain legacy send-tv-btn")
	}
	for _, id := range []string{`id="tv-target"`, `id="web-player-panel"`, `id="tv-player-panel"`, `id="tv-controls"`} {
		if !strings.Contains(playerStr, id) {
			t.Errorf("player.html missing %s", id)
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
	for _, path := range []string{"/", "/player.html", "/lists.html", "/settings.html", "/style.css", "/common.js", "/catalog.js", "/player.js", "/lists.js", "/settings.js"} {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
	}
}
