package m3u

import (
	"context"
	"crypto/sha1" //nolint:gosec // only used to derive short stable ids
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	_ domain.Provider       = (*Provider)(nil)
	_ domain.Refresher      = (*Provider)(nil)
	_ domain.SeriesProvider = (*Provider)(nil)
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
	if kind == domain.Series {
		return p.seriesItems(ctx, categoryID)
	}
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

func (p *Provider) seriesItems(ctx context.Context, categoryID string) ([]domain.Item, error) {
	var items []domain.Item
	indexByID := map[string]int{}
	err := p.scan(ctx, func(e Entry) bool {
		if Classify(e) != domain.Series || (categoryID != "" && e.Group != categoryID) {
			return true
		}
		ps := parseSeriesEntry(e.Name, e.Group)
		sid := seriesID(e.Group, ps.SeriesName)
		if idx, exists := indexByID[sid]; exists {
			if items[idx].Logo == "" && e.Logo != "" {
				items[idx].Logo = e.Logo
			}
			return true
		}
		indexByID[sid] = len(items)
		items = append(items, domain.Item{
			ID: sid, Name: ps.SeriesName, Logo: e.Logo, CategoryID: e.Group, Kind: domain.Series,
		})
		return true
	})
	return items, err
}

func (p *Provider) SeriesInfo(ctx context.Context, id string) (domain.SeriesDetails, error) {
	if !domain.ValidItemID(id) {
		return domain.SeriesDetails{}, fmt.Errorf("%w: bad series id", domain.ErrInvalid)
	}
	var seriesName, seriesLogo string
	bySeason := map[int][]domain.Episode{}
	err := p.scan(ctx, func(e Entry) bool {
		if Classify(e) != domain.Series {
			return true
		}
		ps := parseSeriesEntry(e.Name, e.Group)
		if seriesID(e.Group, ps.SeriesName) != id {
			return true
		}
		if seriesName == "" {
			seriesName = ps.SeriesName
		}
		if seriesLogo == "" && e.Logo != "" {
			seriesLogo = e.Logo
		}
		bySeason[ps.Season] = append(bySeason[ps.Season], domain.Episode{
			ID:     hashID(e.URL),
			Number: ps.Episode,
			Season: ps.Season,
			Title:  ps.EpisodeTitle,
			Logo:   e.Logo,
		})
		return true
	})
	if err != nil {
		return domain.SeriesDetails{}, err
	}
	if len(bySeason) == 0 {
		return domain.SeriesDetails{}, domain.ErrNotFound
	}
	seasonNums := make([]int, 0, len(bySeason))
	for n := range bySeason {
		seasonNums = append(seasonNums, n)
	}
	slices.Sort(seasonNums)
	seasons := make([]domain.Season, 0, len(seasonNums))
	for _, num := range seasonNums {
		eps := bySeason[num]
		domain.SortEpisodes(eps)
		name := fmt.Sprintf("Temporada %d", num)
		if num <= 0 {
			name = "Especiais"
		}
		seasons = append(seasons, domain.Season{
			Number:   num,
			Name:     name,
			Episodes: eps,
		})
	}
	return domain.SeriesDetails{
		ID:      id,
		Name:    seriesName,
		Logo:    seriesLogo,
		Seasons: seasons,
	}, nil
}

func (p *Provider) Stream(ctx context.Context, _ domain.ContentKind, id string) (domain.Stream, error) {
	if !domain.ValidItemID(id) {
		return domain.Stream{}, fmt.Errorf("%w: bad item id", domain.ErrInvalid)
	}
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
		return "", fmt.Errorf("%w: invalid playlist request (%s)", domain.ErrInvalid, redact(err))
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

func seriesID(group, name string) string {
	return hashID("series\x00" + group + "\x00" + strings.ToLower(strings.TrimSpace(name)))
}

func groupLabel(g string) string {
	if g == "" {
		return "Sem categoria"
	}
	return g
}

// redact keeps URLs (which may carry credentials) out of error messages.
func redact(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err.Error()
	}
	return "request failed"
}
