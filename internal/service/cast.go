package service

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

// StreamSealer turns an upstream stream URL into an opaque local proxy path.
type StreamSealer interface {
	SealURL(target string) string
}

// LiveStreamSealer optionally exposes the continuous MPEG-TS live relay endpoint.
type LiveStreamSealer interface {
	SealLiveURL(target string) string
}

// CastService manages DLNA TVs and sends proxied streams to them.
type CastService struct {
	store     domain.TVStore
	ctrl      domain.TVController
	media     *Service
	sealer    StreamSealer
	liveRelay bool
}

func NewCastService(store domain.TVStore, ctrl domain.TVController, media *Service, sealer StreamSealer) *CastService {
	return &CastService{store: store, ctrl: ctrl, media: media, sealer: sealer}
}

// SetLiveRelay toggles sending live channels to DLNA TVs through the buffered MPEG-TS relay.
func (c *CastService) SetLiveRelay(enabled bool) { c.liveRelay = enabled }

func (c *CastService) List(ctx context.Context) ([]domain.TV, error) {
	return c.store.List(ctx)
}

func (c *CastService) Add(ctx context.Context, address string) (domain.TV, error) {
	tv, err := c.ctrl.Inspect(ctx, address)
	if err != nil {
		return domain.TV{}, err
	}
	if err := c.store.Save(ctx, tv); err != nil {
		return domain.TV{}, err
	}
	return tv, nil
}

// DiscoverResult reports both the newly discovered TVs and the full saved list.
type DiscoverResult struct {
	Found int         `json:"found"`
	TVs   []domain.TV `json:"tvs"`
}

func (c *CastService) Discover(ctx context.Context, subnetHint string) (DiscoverResult, error) {
	found, err := c.ctrl.Discover(ctx, subnetHint)
	if err != nil {
		return DiscoverResult{}, err
	}
	for _, tv := range found {
		if err := c.store.Save(ctx, tv); err != nil {
			return DiscoverResult{}, err
		}
	}
	all, err := c.store.List(ctx)
	if err != nil {
		return DiscoverResult{}, err
	}
	return DiscoverResult{Found: len(found), TVs: all}, nil
}

func (c *CastService) Delete(ctx context.Context, id string) error {
	return c.store.Delete(ctx, id)
}

// CastInput identifies the media item to send to a TV.
type CastInput struct {
	PlaylistID string
	Kind       domain.ContentKind
	ItemID     string
	Title      string
	BaseURL    string
}

func (c *CastService) Play(ctx context.Context, tvID string, in CastInput) (domain.TV, error) {
	base, err := validatePublicBaseURL(in.BaseURL)
	if err != nil {
		return domain.TV{}, err
	}
	tv, err := c.store.Get(ctx, tvID)
	if err != nil {
		return domain.TV{}, err
	}
	st, err := c.media.Play(ctx, in.PlaylistID, in.Kind, in.ItemID)
	if err != nil {
		return domain.TV{}, err
	}
	streamURL := base + c.sealer.SealURL(st.URL)
	mime := mimeForStream(in.Kind, in.ItemID, st.URL)
	if in.Kind == domain.Live && c.liveRelay {
		if ls, ok := c.sealer.(LiveStreamSealer); ok {
			streamURL = base + ls.SealLiveURL(st.URL)
			mime = "video/vnd.dlna.mpeg-tts"
		}
	}
	if err := c.ctrl.Play(ctx, tv, streamURL, in.Title, mime); err != nil {
		return domain.TV{}, err
	}
	return tv, nil
}

func (c *CastService) Pause(ctx context.Context, tvID string) error {
	tv, err := c.store.Get(ctx, tvID)
	if err != nil {
		return err
	}
	return c.ctrl.Pause(ctx, tv)
}

func (c *CastService) Resume(ctx context.Context, tvID string) error {
	tv, err := c.store.Get(ctx, tvID)
	if err != nil {
		return err
	}
	return c.ctrl.Resume(ctx, tv)
}

func (c *CastService) Stop(ctx context.Context, tvID string) error {
	tv, err := c.store.Get(ctx, tvID)
	if err != nil {
		return err
	}
	return c.ctrl.Stop(ctx, tv)
}

func (c *CastService) Status(ctx context.Context, tvID string) (domain.TVStatus, error) {
	tv, err := c.store.Get(ctx, tvID)
	if err != nil {
		return domain.TVStatus{}, err
	}
	return c.ctrl.Status(ctx, tv)
}

// SetVolume sets an absolute volume (0-100) or adjusts the current volume by delta.
func (c *CastService) SetVolume(ctx context.Context, tvID string, volume *int, delta int) (int, error) {
	tv, err := c.store.Get(ctx, tvID)
	if err != nil {
		return 0, err
	}
	var target int
	if volume != nil {
		target = *volume
	} else {
		st, err := c.ctrl.Status(ctx, tv)
		if err != nil {
			return 0, err
		}
		target = st.Volume + delta
	}
	target = min(max(target, 0), 100)
	if err := c.ctrl.SetVolume(ctx, tv, target); err != nil {
		return 0, err
	}
	return target, nil
}

func (c *CastService) SetMute(ctx context.Context, tvID string, muted bool) error {
	tv, err := c.store.Get(ctx, tvID)
	if err != nil {
		return err
	}
	return c.ctrl.SetMute(ctx, tv, muted)
}

func validatePublicBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%w: endereço público do servidor inválido", domain.ErrInvalid)
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return "", fmt.Errorf("%w: a TV não consegue acessar localhost; abra pelo IP do servidor ou configure IPTV_PUBLIC_URL", domain.ErrInvalid)
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return "", fmt.Errorf("%w: a TV não consegue acessar %s; abra pelo IP do servidor na rede local ou configure IPTV_PUBLIC_URL", domain.ErrInvalid, host)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func mimeForStream(kind domain.ContentKind, itemID, upstreamURL string) string {
	ext := strings.ToLower(path.Ext(itemID))
	if ext == "" {
		if u, err := url.Parse(upstreamURL); err == nil {
			ext = strings.ToLower(path.Ext(u.Path))
		}
	}
	if kind == domain.Live {
		if ext == ".ts" {
			return "video/vnd.dlna.mpeg-tts"
		}
		return "application/vnd.apple.mpegurl"
	}
	switch ext {
	case ".mkv":
		return "video/x-mkv"
	case ".ts", ".m2ts":
		return "video/vnd.dlna.mpeg-tts"
	case ".webm":
		return "video/webm"
	case ".avi":
		return "video/x-msvideo"
	case ".m3u8":
		return "application/vnd.apple.mpegurl"
	default:
		return "video/mp4"
	}
}
