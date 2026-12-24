// Package xtream talks to Xtream Codes compatible panels (player_api.php).
package xtream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RafaelFernandesBR/ondatv/internal/adapter/httpclient"
	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

const requestTimeout = 60 * time.Second

// Provider reads the catalog of an Xtream panel lazily: categories first,
// then the streams of one category at a time.
type Provider struct {
	pl     domain.Playlist
	client *http.Client
}

var (
	_ domain.Provider  = (*Provider)(nil)
	_ domain.Refresher = (*Provider)(nil)
)

func NewProvider(pl domain.Playlist, client *http.Client) *Provider {
	return &Provider{pl: pl, client: client}
}

// Refresh verifies the Xtream panel is reachable and credentials are valid.
// Xtream catalogs are queried live, so no disk cache needs invalidation.
func (p *Provider) Refresh(ctx context.Context) error {
	_, err := p.Categories(ctx, domain.Live)
	return err
}

// flexString decodes a JSON string or number into a string; panels mix both.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" {
		s = ""
	}
	*f = flexString(s)
	return nil
}

type apiCategory struct {
	ID   flexString `json:"category_id"`
	Name string     `json:"category_name"`
}

type apiStream struct {
	StreamID   flexString `json:"stream_id"`
	SeriesID   flexString `json:"series_id"`
	Name       string     `json:"name"`
	Icon       string     `json:"stream_icon"`
	Cover      string     `json:"cover"`
	CategoryID flexString `json:"category_id"`
	Extension  string     `json:"container_extension"`
}

func actionFor(kind domain.ContentKind) (cats, streams string, err error) {
	switch kind {
	case domain.Live:
		return "get_live_categories", "get_live_streams", nil
	case domain.Movie:
		return "get_vod_categories", "get_vod_streams", nil
	case domain.Series:
		return "get_series_categories", "get_series", nil
	}
	return "", "", fmt.Errorf("%w: unknown kind %q", domain.ErrInvalid, kind)
}

func (p *Provider) Categories(ctx context.Context, kind domain.ContentKind) ([]domain.Category, error) {
	action, _, err := actionFor(kind)
	if err != nil {
		return nil, err
	}
	var raw []apiCategory
	if err := p.call(ctx, action, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]domain.Category, 0, len(raw))
	for _, c := range raw {
		out = append(out, domain.Category{ID: string(c.ID), Name: c.Name})
	}
	return out, nil
}

func (p *Provider) Items(ctx context.Context, kind domain.ContentKind, categoryID string) ([]domain.Item, error) {
	_, action, err := actionFor(kind)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if categoryID != "" {
		q.Set("category_id", categoryID)
	}
	var raw []apiStream
	if err := p.call(ctx, action, q, &raw); err != nil {
		return nil, err
	}
	out := make([]domain.Item, 0, len(raw))
	for _, s := range raw {
		it := domain.Item{Name: s.Name, CategoryID: string(s.CategoryID), Kind: kind, Logo: s.Icon}
		switch kind {
		case domain.Live:
			it.ID = string(s.StreamID)
		case domain.Movie:
			ext := s.Extension
			if ext == "" {
				ext = "mp4"
			}
			it.ID = string(s.StreamID) + "." + ext
		case domain.Series:
			it.ID = string(s.SeriesID)
			it.Logo = s.Cover
		}
		out = append(out, it)
	}
	return out, nil
}

func (p *Provider) Stream(_ context.Context, kind domain.ContentKind, itemID string) (domain.Stream, error) {
	if itemID == "" || strings.ContainsAny(itemID, "/?#\\") {
		return domain.Stream{}, fmt.Errorf("%w: bad item id", domain.ErrInvalid)
	}
	// Built by concatenation: escaped credentials may contain '%'.
	creds := "/" + url.PathEscape(p.pl.Username) + "/" + url.PathEscape(p.pl.Password) + "/"
	switch kind {
	case domain.Live:
		return domain.Stream{URL: p.pl.Host + "/live" + creds + itemID + ".m3u8"}, nil
	case domain.Movie:
		return domain.Stream{URL: p.pl.Host + "/movie" + creds + itemID}, nil
	}
	return domain.Stream{}, fmt.Errorf("%w: kind %q is not playable yet", domain.ErrInvalid, kind)
}

func (p *Provider) call(ctx context.Context, action string, extra url.Values, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	q := url.Values{}
	for k, v := range extra {
		q[k] = v
	}
	q.Set("username", p.pl.Username)
	q.Set("password", p.pl.Password)
	q.Set("action", action)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.pl.Host+"/player_api.php?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrInvalid, err)
	}
	req.Header.Set("User-Agent", httpclient.UserAgent)
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: panel unreachable (%s)", domain.ErrUpstream, errReason(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: panel answered HTTP %d", domain.ErrUpstream, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		// Panels answer [] or {} depending on the account; treat a bad body as upstream failure.
		return fmt.Errorf("%w: unexpected panel response", domain.ErrUpstream)
	}
	return nil
}

// errReason drops the request URL (it carries the password) from net errors.
func errReason(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return "request failed"
}
