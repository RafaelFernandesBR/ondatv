// Package storage persists playlists as a JSON file on disk.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

// PlaylistStore keeps playlists in <dir>/playlists.json (mode 0600).
type PlaylistStore struct {
	path string
	mu   sync.Mutex
}

var _ domain.PlaylistStore = (*PlaylistStore)(nil)

// NewPlaylistStore creates the data directory if needed.
func NewPlaylistStore(dir string) (*PlaylistStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	return &PlaylistStore{path: filepath.Join(dir, "playlists.json")}, nil
}

func (s *PlaylistStore) List(_ context.Context) ([]domain.Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

func (s *PlaylistStore) Get(_ context.Context, id string) (domain.Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return domain.Playlist{}, err
	}
	for _, p := range all {
		if p.ID == id {
			return p, nil
		}
	}
	return domain.Playlist{}, domain.ErrNotFound
}

func (s *PlaylistStore) Save(_ context.Context, p domain.Playlist) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return err
	}
	replaced := false
	for i := range all {
		if all[i].ID == p.ID {
			all[i], replaced = p, true
			break
		}
	}
	if !replaced {
		all = append(all, p)
	}
	return s.write(all)
}

func (s *PlaylistStore) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return err
	}
	kept := all[:0]
	for _, p := range all {
		if p.ID != id {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(all) {
		return domain.ErrNotFound
	}
	return s.write(kept)
}

func (s *PlaylistStore) read() ([]domain.Playlist, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return []domain.Playlist{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read playlists: %w", err)
	}
	var all []domain.Playlist
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("decode playlists: %w", err)
	}
	return all, nil
}

// write replaces the file atomically (temp file + rename).
func (s *PlaylistStore) write(all []domain.Playlist) error {
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return fmt.Errorf("encode playlists: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".playlists-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, os.ErrPermission) {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("replace playlists file: %w", err)
	}
	return nil
}
