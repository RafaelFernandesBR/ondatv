// Package service holds the use cases of ondatv.
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

// DefaultPageSize is used when the caller does not ask for a page size.
const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)

// Service orchestrates playlists and their catalogs.
type Service struct {
	store    domain.PlaylistStore
	provider domain.ProviderFactory
}

func New(store domain.PlaylistStore, providers domain.ProviderFactory) *Service {
	return &Service{store: store, provider: providers}
}

// PlaylistInput is what a user submits to create or edit a playlist.
// An empty Kind lets the service detect it from the URL.
type PlaylistInput struct {
	Name     string
	Kind     domain.PlaylistKind
	URL      string
	Host     string
	Username string
	Password string
}

func (s *Service) List(ctx context.Context) ([]domain.Playlist, error) {
	return s.store.List(ctx)
}

func (s *Service) Create(ctx context.Context, in PlaylistInput) (domain.Playlist, error) {
	p, err := build(domain.Playlist{ID: newID()}, in)
	if err != nil {
		return domain.Playlist{}, err
	}
	return p, s.store.Save(ctx, p)
}

func (s *Service) Update(ctx context.Context, id string, in PlaylistInput) (domain.Playlist, error) {
	cur, err := s.store.Get(ctx, id)
	if err != nil {
		return domain.Playlist{}, err
	}
	if in.Password == "" && in.Username == "" {
		in.Username, in.Password = cur.Username, cur.Password // keep stored credentials
	} else if in.Password == "" {
		in.Password = cur.Password
	}
	p, err := build(domain.Playlist{ID: id}, in)
	if err != nil {
		return domain.Playlist{}, err
	}
	return p, s.store.Save(ctx, p)
}

func (s *Service) Delete(ctx context.Context, id string) error {
	return s.store.Delete(ctx, id)
}

// Refresh forces the playlist provider to re-download or re-validate its data.
func (s *Service) Refresh(ctx context.Context, playlistID string) error {
	prov, err := s.provide(ctx, playlistID)
	if err != nil {
		return err
	}
	if r, ok := prov.(domain.Refresher); ok {
		return r.Refresh(ctx)
	}
	return nil
}

// build applies the input to base, auto-detecting Xtream "get.php" links.
func build(base domain.Playlist, in PlaylistInput) (domain.Playlist, error) {
	base.Name, base.Kind = in.Name, in.Kind
	base.URL, base.Host, base.Username, base.Password = in.URL, in.Host, in.Username, in.Password
	if base.Kind == "" {
		if host, user, pass, ok := detectXtream(in.URL); ok {
			base.Kind, base.URL = domain.KindXtream, ""
			base.Host, base.Username, base.Password = host, user, pass
		} else if in.URL != "" {
			base.Kind = domain.KindM3U
		} else {
			base.Kind = domain.KindXtream
		}
	}
	if err := base.Validate(); err != nil {
		return domain.Playlist{}, err
	}
	return base, nil
}

// detectXtream recognizes links like http://host:port/get.php?username=u&password=p&type=m3u.
func detectXtream(raw string) (host, user, pass string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || !strings.HasSuffix(u.Path, "/get.php") {
		return "", "", "", false
	}
	q := u.Query()
	user, pass = q.Get("username"), q.Get("password")
	if user == "" || pass == "" {
		return "", "", "", false
	}
	return u.Scheme + "://" + u.Host, user, pass, true
}

func (s *Service) provide(ctx context.Context, playlistID string) (domain.Provider, error) {
	p, err := s.store.Get(ctx, playlistID)
	if err != nil {
		return nil, err
	}
	return s.provider.New(p)
}

func (s *Service) Categories(ctx context.Context, playlistID string, kind domain.ContentKind) ([]domain.Category, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("%w: unknown kind %q", domain.ErrInvalid, kind)
	}
	prov, err := s.provide(ctx, playlistID)
	if err != nil {
		return nil, err
	}
	return prov.Categories(ctx, kind)
}

// Page is one slice of a listing.
type Page struct {
	Items   []domain.Item `json:"items"`
	Total   int           `json:"total"`
	HasMore bool          `json:"hasMore"`
}

// ItemsQuery selects items of a playlist.
type ItemsQuery struct {
	Kind       domain.ContentKind
	CategoryID string
	Search     string
	Offset     int
	Limit      int
}

func (s *Service) Items(ctx context.Context, playlistID string, q ItemsQuery) (Page, error) {
	if !q.Kind.Valid() {
		return Page{}, fmt.Errorf("%w: unknown kind %q", domain.ErrInvalid, q.Kind)
	}
	if q.CategoryID == "" && strings.TrimSpace(q.Search) == "" {
		return Page{}, fmt.Errorf("%w: choose a category or type a search", domain.ErrInvalid)
	}
	prov, err := s.provide(ctx, playlistID)
	if err != nil {
		return Page{}, err
	}
	all, err := prov.Items(ctx, q.Kind, q.CategoryID)
	if err != nil {
		return Page{}, err
	}
	if term := strings.ToLower(strings.TrimSpace(q.Search)); term != "" {
		filtered := all[:0]
		for _, it := range all {
			if strings.Contains(strings.ToLower(it.Name), term) {
				filtered = append(filtered, it)
			}
		}
		all = filtered
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultPageSize
	}
	limit = min(limit, MaxPageSize)
	start := min(max(q.Offset, 0), len(all))
	end := min(start+limit, len(all))
	return Page{Items: all[start:end], Total: len(all), HasMore: end < len(all)}, nil
}

// Play resolves the upstream stream of an item.
func (s *Service) Play(ctx context.Context, playlistID string, kind domain.ContentKind, itemID string) (domain.Stream, error) {
	if !kind.Valid() {
		return domain.Stream{}, fmt.Errorf("%w: unknown kind %q", domain.ErrInvalid, kind)
	}
	if !domain.ValidItemID(itemID) {
		return domain.Stream{}, fmt.Errorf("%w: invalid item id", domain.ErrInvalid)
	}
	prov, err := s.provide(ctx, playlistID)
	if err != nil {
		return domain.Stream{}, err
	}
	return prov.Stream(ctx, kind, itemID)
}

// SeriesInfo returns metadata, seasons and episodes for a series item.
func (s *Service) SeriesInfo(ctx context.Context, playlistID, seriesID string) (domain.SeriesDetails, error) {
	if !domain.ValidItemID(seriesID) {
		return domain.SeriesDetails{}, fmt.Errorf("%w: invalid series id", domain.ErrInvalid)
	}
	prov, err := s.provide(ctx, playlistID)
	if err != nil {
		return domain.SeriesDetails{}, err
	}
	sp, ok := prov.(domain.SeriesProvider)
	if !ok {
		return domain.SeriesDetails{}, fmt.Errorf("%w: series not supported by provider", domain.ErrInvalid)
	}
	return sp.SeriesInfo(ctx, seriesID)
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b)
}
