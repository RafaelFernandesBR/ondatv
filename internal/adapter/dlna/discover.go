package dlna

import (
	"context"
	"crypto/sha1" //nolint:gosec // only used to derive short stable device ids
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

const ssdpAddr = "239.255.255.250:1900"

// defaultProbePaths are tried in order when a user enters only an IP address.
var defaultProbePaths = []struct {
	port int
	path string
}{
	{9197, "/dmr"},                        // Samsung Tizen / AllShare DMR
	{7676, "/smp_2_"},                     // Older Samsung Smart TVs
	{7676, "/smp_15_"},                    // Older Samsung Smart TVs
	{52235, "/dmr/SamsungMRDesc.xml"},     // Legacy Samsung
	{1400, "/xml/device_description.xml"}, // Common UPnP renderers
}

// Inspect probes a single TV by IP address (e.g. "192.168.1.12") or full UPnP description URL.
func (c *Client) Inspect(ctx context.Context, address string) (domain.TV, error) {
	raw := strings.TrimSpace(address)
	if raw == "" {
		return domain.TV{}, fmt.Errorf("%w: informe o IP ou endereço da TV", domain.ErrInvalid)
	}

	// Full URL given directly.
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return domain.TV{}, fmt.Errorf("%w: endereço inválido", domain.ErrInvalid)
		}
		if err := c.validateHost(u.Hostname()); err != nil {
			return domain.TV{}, err
		}
		tv, err := c.fetchDescription(ctx, u.String())
		if err != nil {
			return domain.TV{}, fmt.Errorf("%w: não foi possível ler a TV em %s (%w)", domain.ErrUpstream, u.Host, err)
		}
		return tv, nil
	}

	// host:port given -> try /dmr on that port.
	if host, port, err := net.SplitHostPort(raw); err == nil {
		if err := c.validateHost(host); err != nil {
			return domain.TV{}, err
		}
		loc := fmt.Sprintf("http://%s:%s/dmr", host, port)
		tv, err := c.fetchDescription(ctx, loc)
		if err != nil {
			return domain.TV{}, fmt.Errorf("%w: TV não respondeu em %s:%s", domain.ErrUpstream, host, port)
		}
		return tv, nil
	}

	// Bare IP address -> probe common DLNA renderer endpoints.
	if err := c.validateHost(raw); err != nil {
		return domain.TV{}, err
	}
	var lastErr error
	for _, p := range defaultProbePaths {
		loc := fmt.Sprintf("http://%s:%d%s", raw, p.port, p.path)
		tv, err := c.fetchDescription(ctx, loc)
		if err == nil {
			return tv, nil
		}
		lastErr = err
	}
	return domain.TV{}, fmt.Errorf("%w: nenhuma TV DLNA encontrada em %s (%w)", domain.ErrUpstream, raw, lastErr)
}

func (c *Client) validateHost(host string) error {
	if c.allowAnyHost {
		return nil
	}
	ip := net.ParseIP(host)
	if !isPrivateLAN(ip) {
		return fmt.Errorf("%w: use um IP da rede local (por exemplo 192.168.1.12)", domain.ErrInvalid)
	}
	return nil
}

// Discover searches for DLNA TVs using both SSDP multicast and a fast LAN TCP probe.
func (c *Client) Discover(ctx context.Context, subnetHint string) ([]domain.TV, error) {
	var (
		mu   sync.Mutex
		locs = map[string]struct{}{}
	)
	addLoc := func(loc string) {
		loc = strings.TrimSpace(loc)
		if loc == "" {
			return
		}
		mu.Lock()
		locs[loc] = struct{}{}
		mu.Unlock()
	}

	var wg sync.WaitGroup

	// 1. SSDP multicast across private IPv4 interfaces.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for _, loc := range c.discoverSSDP(ctx) {
			addLoc(loc)
		}
	}()

	// 2. Fast TCP probe on port 9197 (Samsung DMR) across candidate /24 LAN subnets.
	// This finds Samsung TVs even when multicast is blocked by the router or inside Docker bridge.
	subnets := candidateSubnets(subnetHint)
	if len(subnets) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, loc := range c.probeSubnets(ctx, subnets) {
				addLoc(loc)
			}
		}()
	}

	wg.Wait()

	// Fetch and parse XML descriptions for every candidate location.
	var (
		resMu sync.Mutex
		byID  = map[string]domain.TV{}
		fwg   sync.WaitGroup
	)
	for loc := range locs {
		fwg.Add(1)
		go func(u string) {
			defer fwg.Done()
			fctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			tv, err := c.fetchDescription(fctx, u)
			if err != nil {
				c.log.Debug("dlna description skipped", "location", u, "err", err)
				return
			}
			resMu.Lock()
			byID[tv.ID] = tv
			resMu.Unlock()
		}(loc)
	}
	fwg.Wait()

	out := make([]domain.TV, 0, len(byID))
	for _, tv := range byID {
		out = append(out, tv)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Host < out[j].Host
	})
	return out, nil
}

func (c *Client) discoverSSDP(ctx context.Context) []string {
	dst, err := net.ResolveUDPAddr("udp4", ssdpAddr)
	if err != nil {
		return nil
	}
	ifaces := privateIPv4Addresses()
	if len(ifaces) == 0 {
		ifaces = []net.IP{net.IPv4zero}
	}

	var (
		mu   sync.Mutex
		locs []string
		wg   sync.WaitGroup
	)
	targets := []string{
		"urn:schemas-upnp-org:device:MediaRenderer:1",
		"urn:schemas-upnp-org:service:AVTransport:1",
	}
	for _, ip := range ifaces {
		wg.Add(1)
		go func(localIP net.IP) {
			defer wg.Done()
			conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: localIP, Port: 0})
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()

			deadline := time.Now().Add(c.ssdpTimeout)
			if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
				deadline = dl
			}
			_ = conn.SetDeadline(deadline)

			for _, st := range targets {
				msg := fmt.Sprintf(
					"M-SEARCH * HTTP/1.1\r\nHOST: %s\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: %s\r\n\r\n",
					ssdpAddr, st,
				)
				_, _ = conn.WriteToUDP([]byte(msg), dst)
			}

			buf := make([]byte, 4096)
			for {
				if ctx.Err() != nil {
					return
				}
				n, _, err := conn.ReadFromUDP(buf)
				if err != nil {
					return
				}
				if loc := parseSSDPLocation(string(buf[:n])); loc != "" {
					mu.Lock()
					locs = append(locs, loc)
					mu.Unlock()
				}
			}
		}(ip)
	}
	wg.Wait()
	return locs
}

func parseSSDPLocation(packet string) string {
	for _, line := range strings.Split(packet, "\n") {
		line = strings.TrimSpace(line)
		if len(line) > 9 && strings.EqualFold(line[:9], "LOCATION:") {
			return strings.TrimSpace(line[9:])
		}
	}
	return ""
}

func (c *Client) probeSubnets(ctx context.Context, prefixes []string) []string {
	jobs := make(chan string, 64)
	var (
		mu   sync.Mutex
		locs []string
		wg   sync.WaitGroup
	)
	const workers = 32
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := net.Dialer{Timeout: c.probeTimeout}
			for ip := range jobs {
				if ctx.Err() != nil {
					continue
				}
				conn, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(ip, "9197"))
				if err != nil {
					continue
				}
				_ = conn.Close()
				mu.Lock()
				locs = append(locs, fmt.Sprintf("http://%s:9197/dmr", ip))
				mu.Unlock()
			}
		}()
	}
sendLoop:
	for _, prefix := range prefixes {
		for host := 1; host <= 254; host++ {
			select {
			case jobs <- fmt.Sprintf("%s.%d", prefix, host):
			case <-ctx.Done():
				break sendLoop
			}
		}
	}
	close(jobs)
	wg.Wait()
	return locs
}

// candidateSubnets picks up to 2 LAN /24 prefixes (e.g. "192.168.1"), preferring subnetHint.
func candidateSubnets(subnetHint string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ip net.IP) {
		v4 := ip.To4()
		if !isPrivateLAN(v4) {
			return
		}
		prefix := fmt.Sprintf("%d.%d.%d", v4[0], v4[1], v4[2])
		if !seen[prefix] && len(out) < 2 {
			seen[prefix] = true
			out = append(out, prefix)
		}
	}

	if h := strings.TrimSpace(subnetHint); h != "" {
		if host, _, err := net.SplitHostPort(h); err == nil {
			h = host
		}
		if ip := net.ParseIP(h); ip != nil {
			add(ip)
		}
	}
	// If the caller gave a real LAN subnet (e.g. from Host header in Docker bridge),
	// prefer non-Docker local interfaces too, but avoid scanning Docker's 172.17-31 bridge unnecessarily.
	for _, ip := range privateIPv4Addresses() {
		v4 := ip.To4()
		if v4 != nil && len(out) > 0 && v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31 {
			continue
		}
		add(ip)
	}
	return out
}

func privateIPv4Addresses() []net.IP {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if v4 := ipNet.IP.To4(); isPrivateLAN(v4) {
			out = append(out, v4)
		}
	}
	return out
}

// ---- UPnP device description XML ----

type upnpRoot struct {
	Device upnpDevice `xml:"device"`
}

type upnpDevice struct {
	DeviceType   string        `xml:"deviceType"`
	FriendlyName string        `xml:"friendlyName"`
	ModelName    string        `xml:"modelName"`
	UDN          string        `xml:"UDN"`
	Services     []upnpService `xml:"serviceList>service"`
	Devices      []upnpDevice  `xml:"deviceList>device"`
}

type upnpService struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

func (c *Client) fetchDescription(ctx context.Context, location string) (domain.TV, error) {
	base, err := url.Parse(location)
	if err != nil {
		return domain.TV{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return domain.TV{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return domain.TV{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return domain.TV{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxXMLBytes))
	if err != nil {
		return domain.TV{}, err
	}
	var root upnpRoot
	if err := xml.Unmarshal(data, &root); err != nil {
		return domain.TV{}, err
	}
	dev, avt, rc := findRenderer(root.Device)
	if avt == "" {
		return domain.TV{}, errors.New("device has no AVTransport service")
	}
	avtURL, err := resolveServiceURL(base, avt)
	if err != nil {
		return domain.TV{}, err
	}
	var rcURL string
	if rc != "" {
		rcURL, _ = resolveServiceURL(base, rc)
	}
	name := strings.TrimSpace(dev.FriendlyName)
	if name == "" {
		name = base.Hostname()
	}
	idSeed := strings.TrimSpace(dev.UDN)
	if idSeed == "" {
		idSeed = location
	}
	tv := domain.TV{
		ID:                  stableID(idSeed),
		Name:                name,
		Host:                base.Hostname(),
		Location:            location,
		AVTransportURL:      avtURL,
		RenderingControlURL: rcURL,
		Model:               strings.TrimSpace(dev.ModelName),
	}
	if err := tv.Validate(); err != nil {
		return domain.TV{}, err
	}
	return tv, nil
}

func findRenderer(d upnpDevice) (dev upnpDevice, avt, rc string) {
	for _, s := range d.Services {
		switch {
		case strings.Contains(s.ServiceType, "AVTransport"):
			avt = strings.TrimSpace(s.ControlURL)
		case strings.Contains(s.ServiceType, "RenderingControl"):
			rc = strings.TrimSpace(s.ControlURL)
		}
	}
	if avt != "" {
		return d, avt, rc
	}
	for _, child := range d.Devices {
		if cd, cavt, crc := findRenderer(child); cavt != "" {
			if cd.FriendlyName == "" {
				cd.FriendlyName = d.FriendlyName
			}
			if cd.ModelName == "" {
				cd.ModelName = d.ModelName
			}
			if cd.UDN == "" {
				cd.UDN = d.UDN
			}
			return cd, cavt, crc
		}
	}
	return upnpDevice{}, "", ""
}

func resolveServiceURL(base *url.URL, raw string) (string, error) {
	ref, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	return base.ResolveReference(ref).String(), nil
}

func stableID(seed string) string {
	sum := sha1.Sum([]byte(seed)) //nolint:gosec
	return hex.EncodeToString(sum[:8])
}
