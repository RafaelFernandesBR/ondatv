package streamproxy

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/RafaelFernandesBR/ondatv/internal/adapter/httpclient"
)

const maxPlaylistBytes = 8 << 20

// Handler serves GET {PathPrefix}{token}. Mount it with a "{token}" path value.
type Handler struct {
	sealer               *Sealer
	client               *http.Client
	log                  *slog.Logger
	redirects            *redirectCache
	playlists            *playlistCache
	diag                 *Diagnostics
	retryDelays          []time.Duration // pauses before each retry of a refused (401/403/429) request
	transientRetryDelays []time.Duration // pauses before each retry of a network/5xx error
}

const (
	redirectTTL     = 5 * time.Minute
	redirectEntries = 512
	playlistTTL     = 15 * time.Second
	playlistEntries = 64
)

// defaultRetryDelays keeps retries few and spaced out: public lists are shared
// and hammering them only makes things worse.
var (
	defaultRetryDelays          = []time.Duration{1500 * time.Millisecond, 3 * time.Second}
	defaultTransientRetryDelays = []time.Duration{400 * time.Millisecond, 1200 * time.Millisecond, 2500 * time.Millisecond}
)

func NewHandler(s *Sealer, client *http.Client, log *slog.Logger) *Handler {
	return &Handler{
		sealer:               s,
		client:               client,
		log:                  log,
		redirects:            newRedirectCache(redirectTTL, redirectEntries),
		playlists:            newPlaylistCache(playlistTTL, playlistEntries),
		diag:                 NewDiagnostics(),
		retryDelays:          defaultRetryDelays,
		transientRetryDelays: defaultTransientRetryDelays,
	}
}

// Diagnostics returns the shared in-memory stability diagnostics collector.
func (h *Handler) Diagnostics() *Diagnostics { return h.diag }

// refusedForNow reports statuses that panels use when every connection slot of
// an account is busy; the slot often frees up within seconds.
func refusedForNow(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusTooManyRequests
}

// transientServerError reports 5xx statuses that often clear on a quick retry or edge switch.
func transientServerError(code int) bool {
	switch code {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// fetch requests target and retries when the provider is temporarily busy,
// returns a 5xx error, or hits a transient network error. It stops as soon as
// the viewer goes away.
func (h *Handler) fetch(r *http.Request, target string) (*http.Response, bool, error) {
	resp, reused, err := h.fetchOnce(r, target)

	var delays []time.Duration
	dropRedirect := false
	switch {
	case err != nil && r.Context().Err() == nil:
		delays = h.transientRetryDelays
		dropRedirect = true
	case err == nil && refusedForNow(resp.StatusCode):
		delays = h.retryDelays
	case err == nil && transientServerError(resp.StatusCode):
		delays = h.transientRetryDelays
		dropRedirect = true
	default:
		return resp, reused, err
	}

	for attempt, delay := range delays {
		status := 0
		edgeHost := hostOf(target)
		if resp != nil {
			status = resp.StatusCode
			if resp.Request != nil && resp.Request.URL != nil {
				edgeHost = resp.Request.URL.Hostname()
			}
			_ = resp.Body.Close()
		}
		cause := classifyFailure(err, status)
		h.log.Debug("retrying stream upstream", "reason", cause, "status", status, "host", edgeHost, "attempt", attempt+1, "in", delay)
		h.diag.Record(DiagEvent{
			Kind:    "retry",
			Reason:  cause,
			Host:    edgeHost,
			Status:  status,
			Attempt: attempt + 1,
		})
		if dropRedirect {
			h.redirects.drop(target)
		}
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return nil, false, r.Context().Err()
		}
		resp, reused, err = h.fetchOnce(r, target)
		if err == nil && !refusedForNow(resp.StatusCode) && !transientServerError(resp.StatusCode) {
			break
		}
		if err != nil && r.Context().Err() != nil {
			break
		}
		if err != nil || (resp != nil && transientServerError(resp.StatusCode)) {
			dropRedirect = true
		}
	}
	return resp, reused, err
}

// fetchOnce requests target, starting from its remembered redirect destination
// when there is one. If that shortcut fails it is forgotten and the original
// URL is tried once, so a stale shortcut never makes playback worse.
func (h *Handler) fetchOnce(r *http.Request, target string) (resp *http.Response, reused bool, err error) {
	start := target
	if final, ok := h.redirects.get(target); ok {
		start, reused = final, true
	}
	resp, err = h.get(r, start)
	if reused && r.Context().Err() == nil && (err != nil || resp.StatusCode >= http.StatusBadRequest) {
		if resp != nil {
			_ = resp.Body.Close()
		}
		h.redirects.drop(target)
		reused = false
		resp, err = h.get(r, target)
	}
	if err == nil && resp.StatusCode < http.StatusBadRequest {
		if final := resp.Request.URL.String(); final != target {
			h.redirects.put(target, final)
		}
	}
	return resp, reused, err
}

func (h *Handler) get(r *http.Request, target string) (*http.Response, error) {
	// Always use GET upstream: many IPTV panels answer HEAD with Content-Length: 0
	// or omit Content-Type, which makes DLNA TVs abort playback immediately.
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", httpclient.UserAgent)
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	return h.client.Do(req)
}

// passthrough lists the upstream headers that matter for playback and seeking.
var passthrough = []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified"}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target, err := h.sealer.Open(r.PathValue("token"))
	if err != nil {
		http.Error(w, "invalid or expired stream token", http.StatusForbidden)
		return
	}
	resp, reused, err := h.fetch(r, target)
	if err != nil {
		if r.Context().Err() == nil { // not just the viewer leaving
			cause := classifyFailure(err, 0)
			h.log.Warn("stream upstream failed", "reason", reason(err), "kind", cause)
			h.diag.Record(DiagEvent{Kind: "upstream_failed", Reason: cause, Host: hostOf(target)})
			if cached, ok := h.playlists.get(target); ok {
				h.serveCachedPlaylist(w, r, target, cached, cause)
				return
			}
		}
		http.Error(w, "provider unreachable", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	h.logUpstream(resp, reused)

	if resp.StatusCode >= http.StatusBadRequest {
		cause := classifyFailure(nil, resp.StatusCode)
		edgeHost := hostOf(target)
		if resp.Request != nil && resp.Request.URL != nil {
			edgeHost = resp.Request.URL.Hostname()
		}
		h.diag.Record(DiagEvent{Kind: "upstream_refused", Reason: cause, Host: edgeHost, Status: resp.StatusCode})
		if transientServerError(resp.StatusCode) || refusedForNow(resp.StatusCode) {
			if cached, ok := h.playlists.get(target); ok {
				h.serveCachedPlaylist(w, r, target, cached, cause)
				return
			}
		}
	}

	br := bufio.NewReaderSize(resp.Body, 4096)
	if head, _ := br.Peek(7); bytes.Equal(head, []byte("#EXTM3U")) {
		h.servePlaylist(w, r, target, resp, br)
		return
	}
	for _, k := range passthrough {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.Header().Set("transferMode.dlna.org", "Streaming")
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, br) // client disconnects end the copy; nothing to report
}

func (h *Handler) servePlaylist(w http.ResponseWriter, r *http.Request, target string, resp *http.Response, body io.Reader) {
	data, err := io.ReadAll(io.LimitReader(body, maxPlaylistBytes))
	if err != nil {
		if cached, ok := h.playlists.get(target); ok {
			h.serveCachedPlaylist(w, r, target, cached, classifyFailure(err, 0))
			return
		}
		http.Error(w, "provider playlist unreadable", http.StatusBadGateway)
		return
	}
	out := RewritePlaylist(string(data), resp.Request.URL, h.sealer.SealURL)
	if resp.StatusCode < http.StatusBadRequest {
		h.playlists.put(target, out)
	}
	writePlaylistResponse(w, r, out)
}

func (h *Handler) serveCachedPlaylist(w http.ResponseWriter, r *http.Request, target, cached, cause string) {
	h.log.Info("playlist fallback served", "reason", cause, "host", hostOf(target))
	h.diag.Record(DiagEvent{Kind: "playlist_fallback", Reason: cause, Host: hostOf(target)})
	writePlaylistResponse(w, r, cached)
}

func writePlaylistResponse(w http.ResponseWriter, r *http.Request, out string) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, out)
}

// logUpstream records what the provider answered, never the URL itself.
func (h *Handler) logUpstream(resp *http.Response, reusedRedirect bool) {
	attrs := []any{
		"status", resp.StatusCode,
		"reused_redirect", reusedRedirect,
		"type", resp.Header.Get("Content-Type"),
		"length", resp.ContentLength,
		"ranges", resp.Header.Get("Accept-Ranges"),
		"ext", path.Ext(resp.Request.URL.Path),
		"hops", redirectChain(resp),
		"sent_range", resp.Request.Header.Get("Range"),
	}
	if resp.StatusCode >= 400 {
		h.log.Warn("provider refused stream", attrs...)
		return
	}
	h.log.Debug("provider stream", attrs...)
}

// redirectChain describes each hop as "status host cookie?" (no paths or
// query strings, which can hold credentials), oldest first.
func redirectChain(resp *http.Response) string {
	var hops []string
	for r := resp; r != nil; r = r.Request.Response {
		hop := strconv.Itoa(r.StatusCode) + " " + r.Request.URL.Hostname()
		if len(r.Header.Values("Set-Cookie")) > 0 {
			hop += " set-cookie"
		}
		hops = append([]string{hop}, hops...)
		if r.Request.Response == nil {
			break
		}
	}
	return strings.Join(hops, " -> ")
}

// reason strips the URL (it may hold credentials) from transport errors.
func reason(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return "request failed"
}
