package domain

import (
	"context"
	"fmt"
	"strings"
)

// TV is a DLNA/UPnP MediaRenderer discovered on the local network or added by IP.
type TV struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Host                string `json:"host"`
	Location            string `json:"location"`
	AVTransportURL      string `json:"avTransportUrl"`
	RenderingControlURL string `json:"renderingControlUrl,omitempty"`
	Model               string `json:"model,omitempty"`
}

// Validate checks the TV fields and normalizes them in place.
func (t *TV) Validate() error {
	t.Name = strings.TrimSpace(t.Name)
	t.Host = strings.TrimSpace(t.Host)
	t.Location = strings.TrimSpace(t.Location)
	t.AVTransportURL = strings.TrimSpace(t.AVTransportURL)
	t.RenderingControlURL = strings.TrimSpace(t.RenderingControlURL)
	t.Model = strings.TrimSpace(t.Model)
	if t.Name == "" {
		return fmt.Errorf("%w: tv name is required", ErrInvalid)
	}
	if t.Host == "" {
		return fmt.Errorf("%w: tv host is required", ErrInvalid)
	}
	if _, err := parseHTTPURL(t.AVTransportURL); err != nil {
		return fmt.Errorf("%w: avTransportUrl: %v", ErrInvalid, err)
	}
	if t.RenderingControlURL != "" {
		if _, err := parseHTTPURL(t.RenderingControlURL); err != nil {
			return fmt.Errorf("%w: renderingControlUrl: %v", ErrInvalid, err)
		}
	}
	return nil
}

// TVStatus reports the live playback and audio state of a TV.
type TVStatus struct {
	State  string `json:"state"`
	Volume int    `json:"volume"`
	Muted  bool   `json:"muted"`
}

// TVStore persists known TVs.
type TVStore interface {
	List(ctx context.Context) ([]TV, error)
	Get(ctx context.Context, id string) (TV, error)
	Save(ctx context.Context, tv TV) error
	Delete(ctx context.Context, id string) error
}

// TVController talks to DLNA/UPnP MediaRenderers on the local network.
type TVController interface {
	// Discover searches the LAN for compatible TVs. subnetHint is an optional
	// IPv4 address (e.g. from the HTTP Host header) used to probe the LAN /24
	// even when running inside Docker bridge mode or when multicast is blocked.
	Discover(ctx context.Context, subnetHint string) ([]TV, error)
	// Inspect probes a TV by IP address or full UPnP description URL.
	Inspect(ctx context.Context, address string) (TV, error)
	Play(ctx context.Context, tv TV, streamURL, title, mimeType string) error
	Pause(ctx context.Context, tv TV) error
	Resume(ctx context.Context, tv TV) error
	Stop(ctx context.Context, tv TV) error
	Status(ctx context.Context, tv TV) (TVStatus, error)
	SetVolume(ctx context.Context, tv TV, volume int) error
	SetMute(ctx context.Context, tv TV, muted bool) error
}
