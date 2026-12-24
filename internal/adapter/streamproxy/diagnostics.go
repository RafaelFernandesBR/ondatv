package streamproxy

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxDiagEvents = 50

// DiagEvent records one stream instability or recovery event (never credentials or paths).
type DiagEvent struct {
	Time       time.Time `json:"time"`
	Kind       string    `json:"kind"`
	Reason     string    `json:"reason"`
	Host       string    `json:"host,omitempty"`
	Status     int       `json:"status,omitempty"`
	Attempt    int       `json:"attempt,omitempty"`
	DurationMs int64     `json:"durationMs,omitempty"`
}

// RelaySession describes a live relay currently feeding a viewer/TV.
type RelaySession struct {
	ID            string    `json:"id"`
	StartedAt     time.Time `json:"startedAt"`
	EdgeHost      string    `json:"edgeHost,omitempty"`
	Mode          string    `json:"mode,omitempty"`
	BytesSent     int64     `json:"bytesSent"`
	BufferUsed    int       `json:"bufferUsed"`
	BufferCap     int       `json:"bufferCap"`
	Reconnects    int       `json:"reconnects"`
	Stalls        int       `json:"stalls"`
	LastError     string    `json:"lastError,omitempty"`
	LastErrorTime time.Time `json:"lastErrorTime,omitempty"`
}

// DiagCounters aggregates lifetime resilience metrics for the process.
type DiagCounters struct {
	TotalRetries      int64 `json:"totalRetries"`
	PlaylistFallbacks int64 `json:"playlistFallbacks"`
	RelayReconnects   int64 `json:"relayReconnects"`
	RelayStalls       int64 `json:"relayStalls"`
	UpstreamErrors    int64 `json:"upstreamErrors"`
}

// DiagSnapshot is the JSON payload returned by GET /api/diagnostics.
type DiagSnapshot struct {
	UptimeSec    int64          `json:"uptimeSec"`
	Counters     DiagCounters   `json:"counters"`
	ActiveRelays []RelaySession `json:"activeRelays"`
	RecentEvents []DiagEvent    `json:"recentEvents"`
}

// Diagnostics tracks bounded in-memory health metrics and recent instability events.
type Diagnostics struct {
	mu        sync.Mutex
	startedAt time.Time
	counters  DiagCounters
	relays    map[string]*RelaySession
	events    []DiagEvent
	nextID    uint64
}

func NewDiagnostics() *Diagnostics {
	return &Diagnostics{
		startedAt: time.Now(),
		relays:    make(map[string]*RelaySession),
		events:    make([]DiagEvent, 0, maxDiagEvents),
	}
}

func (d *Diagnostics) Record(ev DiagEvent) {
	if d == nil {
		return
	}
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch ev.Kind {
	case "retry":
		d.counters.TotalRetries++
	case "playlist_fallback":
		d.counters.PlaylistFallbacks++
	case "relay_reconnect":
		d.counters.RelayReconnects++
	case "stall":
		d.counters.RelayStalls++
	case "upstream_failed", "upstream_refused":
		d.counters.UpstreamErrors++
	}
	if len(d.events) >= maxDiagEvents {
		copy(d.events, d.events[1:])
		d.events[len(d.events)-1] = ev
	} else {
		d.events = append(d.events, ev)
	}
}

func (d *Diagnostics) StartRelay(bufCap int) string {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.nextID++
	id := fmt.Sprintf("relay-%d", d.nextID)
	d.relays[id] = &RelaySession{
		ID:        id,
		StartedAt: time.Now(),
		BufferCap: bufCap,
	}
	return id
}

func (d *Diagnostics) UpdateRelay(id string, fn func(*RelaySession)) {
	if d == nil || id == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if s, ok := d.relays[id]; ok {
		fn(s)
	}
}

func (d *Diagnostics) EndRelay(id string) {
	if d == nil || id == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.relays, id)
}

func (d *Diagnostics) Snapshot() DiagSnapshot {
	if d == nil {
		return DiagSnapshot{
			ActiveRelays: []RelaySession{},
			RecentEvents: []DiagEvent{},
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	relays := make([]RelaySession, 0, len(d.relays))
	for _, s := range d.relays {
		relays = append(relays, *s)
	}
	sort.Slice(relays, func(i, j int) bool {
		return relays[i].StartedAt.After(relays[j].StartedAt)
	})

	// Return newest events first for easier inspection.
	events := make([]DiagEvent, len(d.events))
	for i := range d.events {
		events[i] = d.events[len(d.events)-1-i]
	}

	return DiagSnapshot{
		UptimeSec:    int64(time.Since(d.startedAt).Seconds()),
		Counters:     d.counters,
		ActiveRelays: relays,
		RecentEvents: events,
	}
}

// hostOf extracts only the hostname/IP from a raw URL (never credentials or path).
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// classifyFailure turns an HTTP status or transport error into a compact reason code.
func classifyFailure(err error, status int) string {
	if err != nil {
		if errors.Is(err, errReadStall) {
			return "read_stall"
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return "eof"
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "awaiting response headers") {
			return "header_timeout"
		}
		var opErr *net.OpError
		if errors.As(err, &opErr) && opErr.Op == "dial" && opErr.Timeout() {
			return "dial_timeout"
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return "timeout"
		}
		if strings.Contains(msg, "connection reset") {
			return "conn_reset"
		}
		return "network_error"
	}
	switch {
	case status >= 500:
		return fmt.Sprintf("http_%d", status)
	case status >= 400:
		return fmt.Sprintf("http_%d", status)
	default:
		return "ok"
	}
}
