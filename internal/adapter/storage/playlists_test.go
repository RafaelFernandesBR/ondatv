package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

func TestPlaylistStoreCRUDAndPersistence(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, err := NewPlaylistStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if all, _ := s.List(ctx); len(all) != 0 {
		t.Fatalf("new store not empty: %v", all)
	}
	p := domain.Playlist{ID: "a", Name: "one", Kind: domain.KindM3U, URL: "http://x/l.m3u"}
	if err := s.Save(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Name = "renamed"
	if err := s.Save(ctx, p); err != nil {
		t.Fatal(err)
	}

	reopened, _ := NewPlaylistStore(dir) // simulates a restart
	got, err := reopened.Get(ctx, "a")
	if err != nil || got.Name != "renamed" {
		t.Fatalf("after reopen: %+v, %v", got, err)
	}
	if all, _ := reopened.List(ctx); len(all) != 1 {
		t.Errorf("upsert duplicated the playlist: %v", all)
	}
	if err := reopened.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Get(ctx, "a"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("after delete err = %v", err)
	}
	if err := reopened.Delete(ctx, "a"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("double delete err = %v", err)
	}
}
