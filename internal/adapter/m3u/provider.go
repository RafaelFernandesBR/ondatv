package m3u

import (
	"context"
	"crypto/sha1" //nolint:gosec // only used to derive short stable ids
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/RafaelFernandesBR/ondatv/internal/adapter/httpclient"
	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

const (
	cacheTTL        = 30 * time.Minute
	downloadTimeout = 5 * time.Minute
)

// Provider serves a plain M3U playlist. The raw file is cached on disk and
// scanned on demand, so memory stays flat even for very large lists.
type Provider struct {
	pl       domain.Playlist
	client   *http.Client
	cacheDir string
}

var (
	_ domain.Provider  = (*Provider)(nil)
	_ domain.Refresher = (*Provider)(nil)
)

// NewProvider creates a provider; cacheDir is created on first download.
func NewProvider(pl domain.Playlist, client *http.Client, cacheDir string) *Provider {
	return &Provider{pl: pl, client: client, cacheDir: cacheDir}
}

func (p *Provider) Categories(ctx context.Context, kind domain.ContentKind) ([]domain.Category, error) {
	var cats []domain.Category
	seen := map[string]bool{}
	err := p.scan(ctx, func(e Entry) bool {
		if Classify(e) == kind && !seen[e.Group] {
			seen[e.Group] = true
			cats = append(cats, domain.Category{ID: e.Group, Name: groupLabel(e.Group)})
		}
		return true
	})
	return cats, err
}

func (p *Provider) Items(ctx context.Context, kind domain.ContentKind, categoryID string) ([]domain.Item, error) {
	var items []domain.Item
	err := p.scan(ctx, func(e Entry) bool {
		if Classify(e) == kind && (categoryID == "" || e.Group == categoryID) {
			items = append(items, domain.Item{
				ID: hashID(e.URL), Name: e.Name, Logo: e.Logo, CategoryID: e.Group, Kind: kind,
			})
		}
		return true
	})
	return items, err
}

func (p *Provider) Stream(ctx context.Context, _ domain.ContentKind, id string) (domain.Stream, error) {
	var found string
	err := p.scan(ctx, func(e Entry) bool {
		if hashID(e.URL) == id {
			found = e.URL
			return false
		}
		return true
	})
	if err != nil {
		return domain.Stream{}, err
	}
	if found == "" {
		return domain.Stream{}, domain.ErrNotFound
	}
	return domain.Stream{URL: found}, nil
}

func (p *Provider) scan(ctx context.Context, fn func(Entry) bool) error {
	path, err := p.ensureFile(ctx)
	if err != nil {
		return err
	}
	f, err := os.Open(path) //nolint:gosec // path is the provider's own cache file, never user input
	if err != nil {
		return fmt.Errorf("open cached playlist: %w", err)
	}
	defer func() { _ = f.Close() }()
	return Parse(f, fn)
}

// Refresh forces a fresh download of the M3U playlist into the disk cache,
// bypassing cacheTTL. The existing cached file is only replaced on success.
func (p *Provider) Refresh(ctx context.Context) error {
	_, err := p.downloadFile(ctx)
	return err
}

func (p *Provider) ensureFile(ctx context.Context) (string, error) {
	path := filepath.Join(p.cacheDir, p.pl.ID+".m3u")
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) < cacheTTL {
		return path, nil
	}
	return p.downloadFile(ctx)
}

func (p *Provider) downloadFile(ctx context.Context) (string, error) {
	path := filepath.Join(p.cacheDir, p.pl.ID+".m3u")
	if err := os.MkdirAll(p.cacheDir, 0o700); err != nil {
		return "", fmt.Errorf("create cache dir: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.pl.URL, nil)
	if err != nil {
		return "", fmt.Errorf("%w: %v", domain.ErrInvalid, err)
	}
	req.Header.Set("User-Agent", httpclient.UserAgent)
	resp, err := p.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: download playlist: %s", domain.ErrUpstream, redact(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: playlist answered HTTP %d", domain.ErrUpstream, resp.StatusCode)
	}
	tmp, err := os.CreateTemp(p.cacheDir, ".dl-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("%w: download playlist: %s", domain.ErrUpstream, redact(err))
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", fmt.Errorf("store playlist: %w", err)
	}
	return path, nil
}

func hashID(url string) string {
	sum := sha1.Sum([]byte(url)) //nolint:gosec
	return hex.EncodeToString(sum[:8])
}

func groupLabel(g string) string {
	if g == "" {
		return "Sem categoria"
	}
	return g
}

// redact keeps URLs (which may carry credentials) out of error messages.
func redact(err error) string {
	if ue, ok := err.(interface{ Unwrap() error }); ok && ue.Unwrap() != nil {
		return ue.Unwrap().Error()
	}
	return "request failed"
}
