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

// TVStore keeps discovered/saved TVs in <dir>/devices.json (mode 0600).
type TVStore struct {
	path string
	mu   sync.Mutex
}

var _ domain.TVStore = (*TVStore)(nil)

// NewTVStore creates the data directory if needed.
func NewTVStore(dir string) (*TVStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	return &TVStore{path: filepath.Join(dir, "devices.json")}, nil
}

func (s *TVStore) List(_ context.Context) ([]domain.TV, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

func (s *TVStore) Get(_ context.Context, id string) (domain.TV, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return domain.TV{}, err
	}
	for _, tv := range all {
		if tv.ID == id {
			return tv, nil
		}
	}
	return domain.TV{}, domain.ErrNotFound
}

func (s *TVStore) Save(_ context.Context, tv domain.TV) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return err
	}
	replaced := false
	for i := range all {
		if all[i].ID == tv.ID {
			all[i], replaced = tv, true
			break
		}
	}
	if !replaced {
		all = append(all, tv)
	}
	return s.write(all)
}

func (s *TVStore) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.read()
	if err != nil {
		return err
	}
	kept := all[:0]
	for _, tv := range all {
		if tv.ID != id {
			kept = append(kept, tv)
		}
	}
	if len(kept) == len(all) {
		return domain.ErrNotFound
	}
	return s.write(kept)
}

func (s *TVStore) read() ([]domain.TV, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return []domain.TV{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read devices: %w", err)
	}
	var all []domain.TV
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("decode devices: %w", err)
	}
	return all, nil
}

func (s *TVStore) write(all []domain.TV) error {
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return fmt.Errorf("encode devices: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".devices-*.tmp")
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
		return fmt.Errorf("replace devices file: %w", err)
	}
	return nil
}
