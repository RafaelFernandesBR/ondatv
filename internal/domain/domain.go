// Package domain holds the core types and ports of ondatv.
// It has no I/O and no dependency on any other internal package.
package domain

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

var (
	// ErrNotFound is returned when a playlist or item does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalid is returned when user input is not acceptable.
	ErrInvalid = errors.New("invalid input")
	// ErrUpstream is returned when the IPTV provider fails or answers badly.
	ErrUpstream = errors.New("upstream error")
)

// PlaylistKind says how a playlist is read.
type PlaylistKind string

const (
	KindM3U    PlaylistKind = "m3u"
	KindXtream PlaylistKind = "xtream"
)

// ContentKind is the section of a catalog.
type ContentKind string

const (
	Live   ContentKind = "live"
	Movie  ContentKind = "movie"
	Series ContentKind = "series"
)

// Valid reports whether k is a known content kind.
func (k ContentKind) Valid() bool {
	return k == Live || k == Movie || k == Series
}

// Playlist is a configured IPTV source. Credentials never leave the server.
type Playlist struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Kind     PlaylistKind `json:"kind"`
	URL      string       `json:"url,omitempty"`      // m3u only
	Host     string       `json:"host,omitempty"`     // xtream only
	Username string       `json:"username,omitempty"` // xtream only
	Password string       `json:"password,omitempty"` // xtream only
}

// Validate checks the playlist and normalizes its fields in place.
func (p *Playlist) Validate() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return fmt.Errorf("%w: name is required", ErrInvalid)
	}
	switch p.Kind {
	case KindM3U:
		u, err := parseHTTPURL(p.URL)
		if err != nil {
			return fmt.Errorf("%w: url: %w", ErrInvalid, err)
		}
		p.URL = u.String()
	case KindXtream:
		u, err := parseHTTPURL(p.Host)
		if err != nil {
			return fmt.Errorf("%w: host: %v", ErrInvalid, err)
		}
		p.Host = strings.TrimRight(u.String(), "/")
		p.Username = strings.TrimSpace(p.Username)
		if p.Username == "" || p.Password == "" {
			return fmt.Errorf("%w: username and password are required", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalid, p.Kind)
	}
	return nil
}

func parseHTTPURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("is required")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("must be a valid http(s) address")
	}
	return u, nil
}

// Category groups items inside a content kind.
type Category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Item is one channel, movie or series.
type Item struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Logo       string      `json:"logo,omitempty"`
	CategoryID string      `json:"categoryId,omitempty"`
	Kind       ContentKind `json:"kind"`
}

// Stream is a resolved upstream address. It stays on the server.
type Stream struct {
	URL string
}

// PlaylistStore persists playlists.
type PlaylistStore interface {
	List(ctx context.Context) ([]Playlist, error)
	Get(ctx context.Context, id string) (Playlist, error)
	Save(ctx context.Context, p Playlist) error
	Delete(ctx context.Context, id string) error
}

// Provider reads the catalog of one playlist.
type Provider interface {
	Categories(ctx context.Context, kind ContentKind) ([]Category, error)
	// Items lists items of a kind; an empty categoryID means every category.
	Items(ctx context.Context, kind ContentKind, categoryID string) ([]Item, error)
	Stream(ctx context.Context, kind ContentKind, itemID string) (Stream, error)
}

// ProviderFactory builds the Provider that matches a playlist.
type ProviderFactory interface {
	New(p Playlist) (Provider, error)
}

// Refresher is optionally implemented by providers that support forcing a
// fresh download or re-sync of their catalog on demand.
type Refresher interface {
	Refresh(ctx context.Context) error
}
