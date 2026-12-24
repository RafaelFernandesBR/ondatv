// Package dlna discovers and controls DLNA/UPnP MediaRenderer TVs on the LAN.
package dlna

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

const (
	defaultHTTPTimeout  = 15 * time.Second
	defaultSSDPTimeout  = 1500 * time.Millisecond
	defaultProbeTimeout = 450 * time.Millisecond
	maxXMLBytes         = 256 << 10
)

// Client speaks UPnP SSDP, device description XML and SOAP (AVTransport + RenderingControl).
type Client struct {
	http         *http.Client
	log          *slog.Logger
	ssdpTimeout  time.Duration
	probeTimeout time.Duration
	allowAnyHost bool // tests only
}

var _ domain.TVController = (*Client)(nil)

// New creates a DLNA client that only connects to private RFC 1918 LAN IPv4 addresses.
func New(log *slog.Logger) *Client {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	dialer := &net.Dialer{
		Timeout: 3 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if !isPrivateLAN(ip) {
				return fmt.Errorf("dlna target %s blocked: must be a private LAN IPv4 address", host)
			}
			return nil
		},
	}
	return &Client{
		http: &http.Client{
			Timeout: defaultHTTPTimeout,
			Transport: &http.Transport{
				DialContext:           dialer.DialContext,
				ResponseHeaderTimeout: 12 * time.Second,
				DisableKeepAlives:     true, // some TV UPnP stacks stall on reused sockets
			},
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		log:          log,
		ssdpTimeout:  defaultSSDPTimeout,
		probeTimeout: defaultProbeTimeout,
	}
}

func isPrivateLAN(ip net.IP) bool {
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	return v4.IsPrivate() && !v4.IsLoopback() && !v4.IsLinkLocalUnicast()
}
