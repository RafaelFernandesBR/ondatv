// Package xtream talks to Xtream Codes compatible panels (player_api.php).
package xtream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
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
	_ domain.Provider       = (*Provider)(nil)
	_ domain.Refresher      = (*Provider)(nil)
	_ domain.SeriesProvider = (*Provider)(nil)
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

// flexString decodes a JSON string or number into a string; panels mix both
// and PHP panels often emit null, false, [] or {} for empty fields.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte("false")) || bytes.Equal(b, []byte("true")) {
		*f = ""
		return nil
	}
	if b[0] == '[' || b[0] == '{' {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	*f = flexString(b)
	return nil
}

// flexInt decodes a JSON number or numeric string into an int.
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		if n, err := strconv.Atoi(s); err == nil {
			*f = flexInt(n)
			return nil
		}
		if fl, err := strconv.ParseFloat(s, 64); err == nil {
			*f = flexInt(int(fl))
			return nil
		}
		*f = 0
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexInt(n)
		return nil
	}
	var fl float64
	if err := json.Unmarshal(b, &fl); err == nil {
		*f = flexInt(int(fl))
		return nil
	}
	*f = 0
	return nil
}

type apiCategory struct {
	ID   flexString `json:"category_id"`
	Name flexString `json:"category_name"`
}

type apiStream struct {
	StreamID   flexString `json:"stream_id"`
	SeriesID   flexString `json:"series_id"`
	Name       flexString `json:"name"`
	Title      flexString `json:"title"`
	Icon       flexString `json:"stream_icon"`
	Cover      flexString `json:"cover"`
	CategoryID flexString `json:"category_id"`
	Extension  flexString `json:"container_extension"`
}

type apiSeriesInfo struct {
	Name         flexString `json:"name"`
	Title        flexString `json:"title"`
	Cover        flexString `json:"cover"`
	Plot         flexString `json:"plot"`
	Genre        flexString `json:"genre"`
	ReleaseDate  flexString `json:"releaseDate"`
	ReleaseDate2 flexString `json:"release_date"`
	Rating       flexString `json:"rating"`
}

func (a *apiSeriesInfo) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] == '[' || bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte("false")) {
		*a = apiSeriesInfo{}
		return nil
	}
	type alias apiSeriesInfo
	var v alias
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*a = apiSeriesInfo(v)
	return nil
}

type apiSeason struct {
	SeasonNumber flexInt    `json:"season_number"`
	Name         flexString `json:"name"`
	Overview     flexString `json:"overview"`
	Cover        flexString `json:"cover"`
	CoverBig     flexString `json:"cover_big"`
}

type apiSeasonList []apiSeason

func (l *apiSeasonList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte("false")) {
		*l = nil
		return nil
	}
	if b[0] == '[' {
		var arr []apiSeason
		if err := json.Unmarshal(b, &arr); err != nil {
			return err
		}
		*l = arr
		return nil
	}
	if b[0] == '{' {
		var m map[string]apiSeason
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		out := make([]apiSeason, 0, len(m))
		for k, v := range m {
			if v.SeasonNumber == 0 {
				if n, err := strconv.Atoi(strings.TrimSpace(k)); err == nil {
					v.SeasonNumber = flexInt(n)
				}
			}
			out = append(out, v)
		}
		*l = out
		return nil
	}
	return fmt.Errorf("unexpected seasons json")
}

type apiEpisodeInfo struct {
	Name        flexString `json:"name"`
	Plot        flexString `json:"plot"`
	Description flexString `json:"description"`
	Duration    flexString `json:"duration"`
	MovieImage  flexString `json:"movie_image"`
	CoverBig    flexString `json:"cover_big"`
}

func (a *apiEpisodeInfo) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] == '[' || bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte("false")) {
		*a = apiEpisodeInfo{}
		return nil
	}
	type alias apiEpisodeInfo
	var v alias
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*a = apiEpisodeInfo(v)
	return nil
}

type apiEpisode struct {
	ID         flexString     `json:"id"`
	EpisodeNum flexInt        `json:"episode_num"`
	Season     flexInt        `json:"season"`
	Title      flexString     `json:"title"`
	Extension  flexString     `json:"container_extension"`
	Info       apiEpisodeInfo `json:"info"`
}

// apiEpisodeList decodes a season's episodes whether the PHP panel encoded them
// as a JSON array ([{...}, ...]), an associative object ({"1": {...}}), or null.
type apiEpisodeList []apiEpisode

func (l *apiEpisodeList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte("false")) {
		*l = nil
		return nil
	}
	if b[0] == '[' {
		var arr []apiEpisode
		if err := json.Unmarshal(b, &arr); err != nil {
			return err
		}
		*l = arr
		return nil
	}
	if b[0] == '{' {
		var obj map[string]apiEpisode
		if err := json.Unmarshal(b, &obj); err != nil {
			return err
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]apiEpisode, 0, len(keys))
		for _, k := range keys {
			out = append(out, obj[k])
		}
		*l = out
		return nil
	}
	return fmt.Errorf("unexpected episode list json")
}

type apiEpisodeMap map[string]apiEpisodeList

func (m *apiEpisodeMap) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte("false")) {
		*m = nil
		return nil
	}
	if b[0] == '{' {
		var obj map[string]apiEpisodeList
		if err := json.Unmarshal(b, &obj); err != nil {
			return err
		}
		*m = obj
		return nil
	}
	if b[0] == '[' {
		// PHP encodes empty maps as [] and 0-indexed maps as [[...], [...]].
		var nested []apiEpisodeList
		if err := json.Unmarshal(b, &nested); err == nil {
			obj := make(map[string]apiEpisodeList, len(nested))
			for i, eps := range nested {
				if len(eps) == 0 {
					continue
				}
				seasonNum := i
				if eps[0].Season > 0 {
					seasonNum = int(eps[0].Season)
				}
				key := strconv.Itoa(seasonNum)
				obj[key] = append(obj[key], eps...)
			}
			*m = obj
			return nil
		}
		var flat []apiEpisode
		if err := json.Unmarshal(b, &flat); err == nil {
			obj := make(map[string]apiEpisodeList)
			for _, ep := range flat {
				seasonNum := int(ep.Season)
				if seasonNum <= 0 {
					seasonNum = 1
				}
				key := strconv.Itoa(seasonNum)
				obj[key] = append(obj[key], ep)
			}
			*m = obj
			return nil
		}
		return fmt.Errorf("unexpected episodes array")
	}
	return fmt.Errorf("unexpected episodes json")
}

type apiSeriesResponse struct {
	Seasons  apiSeasonList `json:"seasons"`
	Info     apiSeriesInfo `json:"info"`
	Episodes apiEpisodeMap `json:"episodes"`
}

func (r *apiSeriesResponse) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] == '[' || bytes.Equal(b, []byte("null")) || bytes.Equal(b, []byte("false")) {
		*r = apiSeriesResponse{}
		return nil
	}
	type alias apiSeriesResponse
	var v alias
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*r = apiSeriesResponse(v)
	return nil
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
		out = append(out, domain.Category{ID: string(c.ID), Name: string(c.Name)})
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
		name := strings.TrimSpace(string(s.Name))
		if name == "" {
			name = strings.TrimSpace(string(s.Title))
		}
		it := domain.Item{Name: name, CategoryID: string(s.CategoryID), Kind: kind, Logo: string(s.Icon)}
		switch kind {
		case domain.Live:
			it.ID = string(s.StreamID)
		case domain.Movie:
			it.ID = string(s.StreamID) + "." + sanitizeExt(string(s.Extension))
		case domain.Series:
			id := strings.TrimSpace(string(s.SeriesID))
			if !domain.ValidItemID(id) {
				continue
			}
			it.ID = id
			if it.Name == "" {
				it.Name = "Série " + id
			}
			if cover := strings.TrimSpace(string(s.Cover)); cover != "" {
				it.Logo = cover
			}
		}
		out = append(out, it)
	}
	return out, nil
}

func (p *Provider) SeriesInfo(ctx context.Context, seriesID string) (domain.SeriesDetails, error) {
	if !domain.ValidItemID(seriesID) {
		return domain.SeriesDetails{}, fmt.Errorf("%w: bad series id", domain.ErrInvalid)
	}
	q := url.Values{}
	q.Set("series_id", seriesID)
	var raw apiSeriesResponse
	if err := p.call(ctx, "get_series_info", q, &raw); err != nil {
		return domain.SeriesDetails{}, err
	}

	seasonMeta := make(map[int]apiSeason, len(raw.Seasons))
	for _, s := range raw.Seasons {
		if int(s.SeasonNumber) >= 0 {
			seasonMeta[int(s.SeasonNumber)] = s
		}
	}

	bySeason := make(map[int][]domain.Episode, len(raw.Episodes))
	for key, eps := range raw.Episodes {
		if len(eps) == 0 {
			continue
		}
		seasonNum, keyErr := strconv.Atoi(strings.TrimSpace(key))
		for _, ep := range eps {
			rawID := strings.TrimSpace(string(ep.ID))
			if !domain.ValidItemID(rawID) {
				continue
			}
			sn := seasonNum
			if keyErr != nil || sn < 0 {
				sn = int(ep.Season)
				if sn < 0 {
					sn = 1
				}
			} else if sn == 0 && ep.Season > 0 {
				sn = int(ep.Season)
			}
			epNum := max(int(ep.EpisodeNum), 0)
			title := strings.TrimSpace(string(ep.Title))
			if title == "" {
				title = strings.TrimSpace(string(ep.Info.Name))
			}
			if title == "" && epNum > 0 {
				title = fmt.Sprintf("Episódio %d", epNum)
			}
			plot := strings.TrimSpace(string(ep.Info.Plot))
			if plot == "" {
				plot = strings.TrimSpace(string(ep.Info.Description))
			}
			logo := strings.TrimSpace(string(ep.Info.MovieImage))
			if logo == "" {
				logo = strings.TrimSpace(string(ep.Info.CoverBig))
			}
			bySeason[sn] = append(bySeason[sn], domain.Episode{
				ID:       rawID + "." + sanitizeExt(string(ep.Extension)),
				Number:   epNum,
				Season:   sn,
				Title:    title,
				Plot:     plot,
				Duration: strings.TrimSpace(string(ep.Info.Duration)),
				Logo:     logo,
			})
		}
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
		for i := range eps {
			if eps[i].Title == "" {
				eps[i].Title = fmt.Sprintf("Episódio %d", i+1)
			}
		}
		meta := seasonMeta[num]
		name := strings.TrimSpace(string(meta.Name))
		if name == "" {
			name = defaultSeasonName(num)
		}
		logo := strings.TrimSpace(string(meta.Cover))
		if logo == "" {
			logo = strings.TrimSpace(string(meta.CoverBig))
		}
		seasons = append(seasons, domain.Season{
			Number:   num,
			Name:     name,
			Overview: strings.TrimSpace(string(meta.Overview)),
			Logo:     logo,
			Episodes: eps,
		})
	}

	seriesName := strings.TrimSpace(string(raw.Info.Name))
	if seriesName == "" {
		seriesName = strings.TrimSpace(string(raw.Info.Title))
	}
	if seriesName == "" && len(seasons) == 0 {
		return domain.SeriesDetails{}, domain.ErrNotFound
	}
	if seriesName == "" {
		seriesName = "Série " + seriesID
	}
	releaseDate := strings.TrimSpace(string(raw.Info.ReleaseDate))
	if releaseDate == "" {
		releaseDate = strings.TrimSpace(string(raw.Info.ReleaseDate2))
	}

	return domain.SeriesDetails{
		ID:          seriesID,
		Name:        seriesName,
		Logo:        strings.TrimSpace(string(raw.Info.Cover)),
		Plot:        strings.TrimSpace(string(raw.Info.Plot)),
		Genre:       strings.TrimSpace(string(raw.Info.Genre)),
		ReleaseDate: releaseDate,
		Rating:      strings.TrimSpace(string(raw.Info.Rating)),
		Seasons:     seasons,
	}, nil
}

func (p *Provider) Stream(_ context.Context, kind domain.ContentKind, itemID string) (domain.Stream, error) {
	if !domain.ValidItemID(itemID) {
		return domain.Stream{}, fmt.Errorf("%w: bad item id", domain.ErrInvalid)
	}
	// Built by concatenation: escaped credentials may contain '%'.
	creds := "/" + url.PathEscape(p.pl.Username) + "/" + url.PathEscape(p.pl.Password) + "/"
	switch kind {
	case domain.Live:
		return domain.Stream{URL: p.pl.Host + "/live" + creds + itemID + ".m3u8"}, nil
	case domain.Movie:
		return domain.Stream{URL: p.pl.Host + "/movie" + creds + itemID}, nil
	case domain.Series:
		return domain.Stream{URL: p.pl.Host + "/series" + creds + itemID}, nil
	}
	return domain.Stream{}, fmt.Errorf("%w: kind %q is not playable yet", domain.ErrInvalid, kind)
}

func sanitizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if len(ext) == 0 || len(ext) > 10 {
		return "mp4"
	}
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return "mp4"
		}
	}
	return ext
}

func defaultSeasonName(num int) string {
	if num <= 0 {
		return "Especiais"
	}
	return fmt.Sprintf("Temporada %d", num)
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
		return fmt.Errorf("%w: invalid panel request (%s)", domain.ErrInvalid, errReason(err))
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
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err.Error()
	}
	return "request failed"
}
