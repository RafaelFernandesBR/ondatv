package streamproxy

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/RafaelFernandesBR/ondatv/internal/adapter/httpclient"
)

// LivePathPrefix is where the continuous MPEG-TS live relay is mounted.
const LivePathPrefix = "/live/"

var errReadStall = errors.New("upstream read stalled")

const (
	defaultRelayBufferBytes = 2 << 20 // 2 MiB per active live relay
	defaultStallTimeout     = 8 * time.Second
	defaultMaxOutage        = 45 * time.Second
	relayChunkSize          = 32 * 1024
	maxSeenSegments         = 64
)

var defaultReconnectDelays = []time.Duration{
	500 * time.Millisecond,
	1 * time.Second,
	2 * time.Second,
	4 * time.Second,
}

// RelayHandler serves GET /live/{token} as a continuous, self-healing MPEG-TS stream
// backed by a bounded circular buffer. It absorbs transient provider errors, edge rotations
// (404/5xx/dial timeouts) and read stalls without dropping the TV's HTTP connection.
type RelayHandler struct {
	sealer          *Sealer
	client          *http.Client
	redirects       *redirectCache
	diag            *Diagnostics
	log             *slog.Logger
	bufferBytes     int
	stallTimeout    time.Duration
	maxOutage       time.Duration
	reconnectDelays []time.Duration
}

// NewRelayHandler creates a live relay sharing the sealer, redirect cache and diagnostics.
func NewRelayHandler(h *Handler, bufferMB int) *RelayHandler {
	bufBytes := defaultRelayBufferBytes
	if bufferMB > 0 {
		bufBytes = bufferMB << 20
	}
	return &RelayHandler{
		sealer:          h.sealer,
		client:          h.client,
		redirects:       h.redirects,
		diag:            h.diag,
		log:             h.log,
		bufferBytes:     bufBytes,
		stallTimeout:    defaultStallTimeout,
		maxOutage:       defaultMaxOutage,
		reconnectDelays: defaultReconnectDelays,
	}
}

func (h *RelayHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target, err := h.sealer.Open(r.PathValue("token"))
	if err != nil {
		http.Error(w, "invalid or expired stream token", http.StatusForbidden)
		return
	}

	w.Header().Set("Content-Type", "video/vnd.dlna.mpeg-tts")
	w.Header().Set("transferMode.dlna.org", "Streaming")
	w.Header().Set("contentFeatures.dlna.org", "DLNA.ORG_OP=00;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	ring := newRingBuffer(h.bufferBytes)
	sessionID := h.diag.StartRelay(ring.Cap())
	defer h.diag.EndRelay(sessionID)

	go h.produce(ctx, sessionID, target, ring)

	buf := make([]byte, relayChunkSize)
	// Wait for the first chunk before committing 200 OK so an immediately dead
	// channel still returns 502 instead of an empty 200.
	n, err := ring.Read(buf)
	if n == 0 {
		if ctx.Err() == nil {
			h.log.Warn("live relay failed before first byte", "session", sessionID, "host", hostOf(target), "err", err)
			http.Error(w, "provider unreachable", http.StatusBadGateway)
		}
		return
	}

	rc := http.NewResponseController(w)
	w.WriteHeader(http.StatusOK)
	var totalSent int64
	for {
		if n > 0 {
			written, werr := w.Write(buf[:n])
			totalSent += int64(written)
			h.diag.UpdateRelay(sessionID, func(s *RelaySession) {
				s.BytesSent = totalSent
				s.BufferUsed = ring.Len()
			})
			if werr != nil {
				cancel()
				break
			}
			_ = rc.Flush()
		}
		if err != nil {
			break
		}
		n, err = ring.Read(buf)
	}
	h.log.Info("live relay stopped", "session", sessionID, "bytes", totalSent)
}

func (h *RelayHandler) produce(ctx context.Context, sessionID, target string, ring *ringBuffer) {
	defer func() {
		ring.Close(io.EOF)
	}()

	lastGood := time.Now()
	needSync := false
	attempt := 0
	var outageStart time.Time
	totalReconnects := 0

	for ctx.Err() == nil {
		gotBytes, err := h.runOnce(ctx, sessionID, target, ring, &lastGood, &needSync, &outageStart, &attempt)
		if ctx.Err() != nil {
			return
		}
		if gotBytes {
			attempt = 0
		}
		if err == nil {
			err = io.EOF
		}

		cause := classifyFailure(err, statusFromErr(err))
		isStall := errors.Is(err, errReadStall)
		if outageStart.IsZero() {
			outageStart = time.Now()
		}
		if time.Since(lastGood) >= h.maxOutage {
			h.log.Warn("live relay gave up after outage", "session", sessionID, "reason", cause, "outage", time.Since(lastGood).Round(time.Millisecond))
			h.diag.Record(DiagEvent{
				Kind:       "upstream_failed",
				Reason:     cause,
				Host:       hostOf(target),
				DurationMs: time.Since(lastGood).Milliseconds(),
			})
			ring.Close(err)
			return
		}

		// Force a fresh origin redirect on reconnect so dead/expired edges are replaced.
		h.redirects.drop(target)
		needSync = true
		totalReconnects++

		kind := "relay_reconnect"
		if isStall {
			kind = "stall"
		}
		h.diag.UpdateRelay(sessionID, func(s *RelaySession) {
			s.Reconnects = totalReconnects
			if isStall {
				s.Stalls++
			}
			s.LastError = cause
			s.LastErrorTime = time.Now()
			s.BufferUsed = ring.Len()
		})
		h.diag.Record(DiagEvent{
			Kind:    kind,
			Reason:  cause,
			Host:    hostOf(target),
			Status:  statusFromErr(err),
			Attempt: attempt + 1,
		})

		delay := h.reconnectDelays[min(attempt, len(h.reconnectDelays)-1)]
		if attempt == 0 {
			h.log.Info("live relay reconnecting", "session", sessionID, "reason", cause, "in", delay)
		} else {
			h.log.Debug("live relay reconnecting", "session", sessionID, "reason", cause, "attempt", attempt+1, "in", delay)
		}
		attempt++

		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
	}
}

type httpStatusError struct {
	code int
	host string
}

func (e httpStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.code) }

func statusFromErr(err error) int {
	var se httpStatusError
	if errors.As(err, &se) {
		return se.code
	}
	return 0
}

func (h *RelayHandler) runOnce(
	ctx context.Context,
	sessionID, target string,
	ring *ringBuffer,
	lastGood *time.Time,
	needSync *bool,
	outageStart *time.Time,
	attempt *int,
) (bool, error) {
	resp, err := h.openUpstream(ctx, target)
	if err != nil {
		return false, err
	}

	edgeHost := hostOf(target)
	if resp.Request != nil && resp.Request.URL != nil {
		edgeHost = resp.Request.URL.Hostname()
	}
	h.diag.UpdateRelay(sessionID, func(s *RelaySession) { s.EdgeHost = edgeHost })

	br := bufio.NewReaderSize(resp.Body, 4096)
	var peekStalled atomic.Bool
	peekTimer := time.AfterFunc(h.stallTimeout, func() {
		peekStalled.Store(true)
		_ = resp.Body.Close()
	})
	head, peekErr := br.Peek(7)
	peekTimer.Stop()
	if peekStalled.Load() {
		return false, errReadStall
	}
	if peekErr != nil && len(head) == 0 {
		_ = resp.Body.Close()
		return false, peekErr
	}

	if bytes.Equal(head, []byte("#EXTM3U")) {
		h.diag.UpdateRelay(sessionID, func(s *RelaySession) { s.Mode = "hls" })
		data, err := io.ReadAll(io.LimitReader(br, maxPlaylistBytes))
		_ = resp.Body.Close()
		if err != nil {
			return false, err
		}
		return h.runHLS(ctx, sessionID, resp.Request.URL, string(data), ring, lastGood, needSync, outageStart, attempt)
	}

	// Continuous MPEG-TS upstream.
	defer func() { _ = resp.Body.Close() }()
	h.diag.UpdateRelay(sessionID, func(s *RelaySession) { s.Mode = "mpegts" })
	return h.copyWithStall(ctx, sessionID, resp.Body, br, ring, lastGood, needSync, outageStart, attempt)
}

func (h *RelayHandler) openUpstream(ctx context.Context, target string) (*http.Response, error) {
	start := target
	reused := false
	if final, ok := h.redirects.get(target); ok {
		start, reused = final, true
	}
	resp, err := h.doGet(ctx, start)
	if reused && ctx.Err() == nil && (err != nil || resp.StatusCode >= http.StatusBadRequest) {
		if resp != nil {
			_ = resp.Body.Close()
		}
		h.redirects.drop(target)
		resp, err = h.doGet(ctx, target)
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= http.StatusBadRequest {
		host := hostOf(target)
		if resp.Request != nil && resp.Request.URL != nil {
			host = resp.Request.URL.Hostname()
		}
		_ = resp.Body.Close()
		return nil, httpStatusError{code: resp.StatusCode, host: host}
	}
	if resp.Request != nil && resp.Request.URL != nil {
		if final := resp.Request.URL.String(); final != target {
			h.redirects.put(target, final)
		}
	}
	return resp, nil
}

func (h *RelayHandler) doGet(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpclient.UserAgent)
	return h.client.Do(req)
}

// runHLS follows a live HLS playlist (resolving master -> variant if needed) and writes
// its MPEG-TS segments sequentially into ring. Any unrecoverable error returns to produce()
// so it can re-authenticate from the channel's origin URL and switch edges cleanly.
func (h *RelayHandler) runHLS(
	ctx context.Context,
	sessionID string,
	baseURL *url.URL,
	initialBody string,
	ring *ringBuffer,
	lastGood *time.Time,
	needSync *bool,
	outageStart *time.Time,
	attempt *int,
) (bool, error) {
	mediaURL := baseURL.String()
	body := initialBody
	curBase := baseURL

	// If this is a master playlist, pick the highest-bandwidth variant once.
	if variant := pickHLSVariant(body, curBase); variant != "" {
		resp, err := h.doGet(ctx, variant)
		if err != nil {
			return false, err
		}
		if resp.StatusCode >= http.StatusBadRequest {
			code := resp.StatusCode
			_ = resp.Body.Close()
			return false, httpStatusError{code: code, host: hostOf(variant)}
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBytes))
		_ = resp.Body.Close()
		if err != nil {
			return false, err
		}
		curBase = resp.Request.URL
		mediaURL = curBase.String()
		body = string(data)
	}

	seen := make([]string, 0, maxSeenSegments)
	seenSet := make(map[string]struct{}, maxSeenSegments)
	markSeen := func(seg string) {
		if _, ok := seenSet[seg]; ok {
			return
		}
		if len(seen) >= maxSeenSegments {
			delete(seenSet, seen[0])
			seen = seen[1:]
		}
		seen = append(seen, seg)
		seenSet[seg] = struct{}{}
	}

	gotAny := false
	firstLoad := true
	stalePolls := 0

	for ctx.Err() == nil {
		segs, targetDur, encrypted := parseMediaPlaylist(body, curBase)
		if encrypted {
			h.log.Warn("live relay saw encrypted HLS playlist; segments may not decode", "session", sessionID)
		}
		if len(segs) == 0 {
			return gotAny, errors.New("empty hls playlist")
		}

		// On the first fetch of a live list, start from the last 2 segments for low latency.
		startIdx := 0
		if firstLoad && len(segs) > 2 {
			startIdx = len(segs) - 2
			for _, old := range segs[:startIdx] {
				markSeen(old)
			}
		}
		firstLoad = false

		fetchedThisRound := 0
		for _, segURL := range segs[startIdx:] {
			if ctx.Err() != nil {
				return gotAny, ctx.Err()
			}
			if _, ok := seenSet[segURL]; ok {
				continue
			}
			resp, err := h.doGet(ctx, segURL)
			if err != nil {
				return gotAny, err
			}
			if resp.StatusCode >= http.StatusBadRequest {
				code := resp.StatusCode
				_ = resp.Body.Close()
				return gotAny, httpStatusError{code: code, host: hostOf(segURL)}
			}
			wrote, cerr := h.copyWithStall(ctx, sessionID, resp.Body, resp.Body, ring, lastGood, needSync, outageStart, attempt)
			_ = resp.Body.Close()
			if wrote {
				gotAny = true
				fetchedThisRound++
				markSeen(segURL)
			}
			if cerr != nil {
				return gotAny, cerr
			}
		}

		if fetchedThisRound == 0 {
			stalePolls++
			if stalePolls >= 4 {
				return gotAny, errReadStall
			}
		} else {
			stalePolls = 0
		}

		wait := targetDur / 2
		if wait < time.Second {
			wait = time.Second
		}
		if wait > 4*time.Second {
			wait = 4 * time.Second
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return gotAny, ctx.Err()
		}

		resp, err := h.doGet(ctx, mediaURL)
		if err != nil {
			return gotAny, err
		}
		if resp.StatusCode >= http.StatusBadRequest {
			code := resp.StatusCode
			_ = resp.Body.Close()
			return gotAny, httpStatusError{code: code, host: hostOf(mediaURL)}
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBytes))
		_ = resp.Body.Close()
		if err != nil {
			return gotAny, err
		}
		curBase = resp.Request.URL
		body = string(data)
	}
	return gotAny, ctx.Err()
}

func (h *RelayHandler) copyWithStall(
	ctx context.Context,
	sessionID string,
	closer io.Closer,
	src io.Reader,
	ring *ringBuffer,
	lastGood *time.Time,
	needSync *bool,
	outageStart *time.Time,
	attempt *int,
) (bool, error) {
	buf := make([]byte, relayChunkSize)
	gotAny := false
	for {
		if ctx.Err() != nil {
			return gotAny, ctx.Err()
		}
		var stalled atomic.Bool
		timer := time.AfterFunc(h.stallTimeout, func() {
			stalled.Store(true)
			_ = closer.Close()
		})
		n, err := src.Read(buf)
		timer.Stop()

		if n > 0 {
			chunk := buf[:n]
			if *needSync {
				chunk = alignTSSync(chunk)
				*needSync = false
			}
			if len(chunk) > 0 {
				if _, werr := ring.Write(chunk); werr != nil {
					return gotAny, werr
				}
				gotAny = true
				*lastGood = time.Now()
				if !outageStart.IsZero() {
					h.log.Info("live relay recovered", "session", sessionID, "downtime_ms", time.Since(*outageStart).Milliseconds(), "attempts", *attempt)
					*outageStart = time.Time{}
					*attempt = 0
				}
				h.diag.UpdateRelay(sessionID, func(s *RelaySession) {
					s.BufferUsed = ring.Len()
				})
			}
		}
		if stalled.Load() {
			return gotAny, errReadStall
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return gotAny, nil
			}
			return gotAny, err
		}
	}
}

// pickHLSVariant returns the highest-bandwidth variant URL if body is an HLS master playlist.
func pickHLSVariant(body string, base *url.URL) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	bestBW := -1
	bestURL := ""
	expectURI := false
	curBW := 0
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			expectURI = true
			curBW = parseBandwidth(line)
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if expectURI {
			expectURI = false
			if u, err := base.Parse(line); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
				if curBW > bestBW {
					bestBW = curBW
					bestURL = u.String()
				}
			}
		}
	}
	return bestURL
}

func parseBandwidth(line string) int {
	idx := strings.Index(line, "BANDWIDTH=")
	if idx < 0 {
		return 0
	}
	rest := line[idx+len("BANDWIDTH="):]
	if comma := strings.IndexByte(rest, ','); comma >= 0 {
		rest = rest[:comma]
	}
	n, _ := strconv.Atoi(strings.TrimSpace(rest))
	return n
}

func parseMediaPlaylist(body string, base *url.URL) (segments []string, targetDur time.Duration, encrypted bool) {
	targetDur = 4 * time.Second
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
			if secs, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:"))); err == nil && secs > 0 {
				targetDur = time.Duration(secs) * time.Second
			}
		case strings.HasPrefix(line, "#EXT-X-KEY:") && strings.Contains(line, "METHOD=AES-128"):
			encrypted = true
		case strings.HasPrefix(line, "#"):
		default:
			if u, err := base.Parse(line); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
				segments = append(segments, u.String())
			}
		}
	}
	return segments, targetDur, encrypted
}
