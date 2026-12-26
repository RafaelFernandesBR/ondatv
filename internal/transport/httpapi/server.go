// Package httpapi exposes the service over HTTP/JSON and serves the web UI.
package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
	"github.com/RafaelFernandesBR/ondatv/internal/service"
)

// Sealer turns an upstream URL into a proxy path the browser can request.
type Sealer interface {
	SealURL(target string) string
}

// Deps are everything the HTTP layer needs.
type Deps struct {
	Service     *service.Service
	Cast        *service.CastService
	Sealer      Sealer
	Stream      http.Handler // serves /stream/{token}
	LiveStream  http.Handler // optional continuous MPEG-TS live relay (/live/{token})
	Diagnostics func() any   // optional GET /api/diagnostics provider
	Web         fs.FS        // static UI (index.html at the root)
	Log         *slog.Logger
	AuthUser    string // optional HTTP Basic Auth
	AuthPass    string
	PublicURL   string // optional base URL reachable by DLNA TVs (e.g. http://192.168.1.17:8088)
}

// New builds the root handler.
func New(d Deps) http.Handler {
	s := &server{d: d}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /api/playlists", s.listPlaylists)
	mux.HandleFunc("POST /api/playlists", s.createPlaylist)
	mux.HandleFunc("PUT /api/playlists/{id}", s.updatePlaylist)
	mux.HandleFunc("DELETE /api/playlists/{id}", s.deletePlaylist)
	mux.HandleFunc("POST /api/playlists/{id}/refresh", s.refreshPlaylist)
	mux.HandleFunc("GET /api/playlists/{id}/categories", s.categories)
	mux.HandleFunc("GET /api/playlists/{id}/items", s.items)
	mux.HandleFunc("GET /api/playlists/{id}/series/{seriesId}", s.seriesInfo)
	mux.HandleFunc("POST /api/playlists/{id}/play", s.play)
	if d.Cast != nil {
		mux.HandleFunc("GET /api/tvs", s.listTVs)
		mux.HandleFunc("POST /api/tvs/discover", s.discoverTVs)
		mux.HandleFunc("POST /api/tvs", s.addTV)
		mux.HandleFunc("DELETE /api/tvs/{id}", s.deleteTV)
		mux.HandleFunc("POST /api/tvs/{id}/play", s.castPlay)
		mux.HandleFunc("POST /api/tvs/{id}/pause", s.castPause)
		mux.HandleFunc("POST /api/tvs/{id}/resume", s.castResume)
		mux.HandleFunc("POST /api/tvs/{id}/stop", s.castStop)
		mux.HandleFunc("GET /api/tvs/{id}/status", s.castStatus)
		mux.HandleFunc("POST /api/tvs/{id}/volume", s.castVolume)
		mux.HandleFunc("POST /api/tvs/{id}/mute", s.castMute)
	}
	if d.Diagnostics != nil {
		mux.HandleFunc("GET /api/diagnostics", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, d.Diagnostics())
		})
	}
	mux.Handle("GET /stream/{token}", d.Stream)
	if d.LiveStream != nil {
		mux.Handle("GET /live/{token}", d.LiveStream)
	}
	mux.Handle("/", http.FileServerFS(d.Web))

	var h http.Handler = mux
	h = basicAuth(h, d.AuthUser, d.AuthPass)
	h = logRequests(h, d.Log)
	h = recoverPanics(h, d.Log)
	return h
}

type server struct{ d Deps }

// playlistView is the safe representation sent to the browser: no secrets.
type playlistView struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Kind        domain.PlaylistKind `json:"kind"`
	Host        string              `json:"host,omitempty"`
	Username    string              `json:"username,omitempty"`
	HasPassword bool                `json:"hasPassword"`
	URL         string              `json:"url,omitempty"` // query string removed
}

func view(p domain.Playlist) playlistView {
	v := playlistView{ID: p.ID, Name: p.Name, Kind: p.Kind, Host: p.Host, Username: p.Username, HasPassword: p.Password != ""}
	if u, err := url.Parse(p.URL); err == nil && p.URL != "" {
		u.RawQuery, u.User = "", nil
		v.URL = u.String()
	}
	return v
}

type playlistRequest struct {
	Name     string              `json:"name"`
	Kind     domain.PlaylistKind `json:"kind"`
	URL      string              `json:"url"`
	Host     string              `json:"host"`
	Username string              `json:"username"`
	Password string              `json:"password"`
}

func (r playlistRequest) input() service.PlaylistInput {
	return service.PlaylistInput{Name: r.Name, Kind: r.Kind, URL: r.URL, Host: r.Host, Username: r.Username, Password: r.Password}
}

func (s *server) listPlaylists(w http.ResponseWriter, r *http.Request) {
	all, err := s.d.Service.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]playlistView, 0, len(all))
	for _, p := range all {
		out = append(out, view(p))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) createPlaylist(w http.ResponseWriter, r *http.Request) {
	var req playlistRequest
	if !decode(w, r, &req) {
		return
	}
	p, err := s.d.Service.Create(r.Context(), req.input())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, view(p))
}

func (s *server) updatePlaylist(w http.ResponseWriter, r *http.Request) {
	var req playlistRequest
	if !decode(w, r, &req) {
		return
	}
	p, err := s.d.Service.Update(r.Context(), r.PathValue("id"), req.input())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view(p))
}

func (s *server) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Service.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) refreshPlaylist(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Service.Refresh(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) categories(w http.ResponseWriter, r *http.Request) {
	cats, err := s.d.Service.Categories(r.Context(), r.PathValue("id"), domain.ContentKind(r.URL.Query().Get("kind")))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if cats == nil {
		cats = []domain.Category{}
	}
	writeJSON(w, http.StatusOK, cats)
}

func (s *server) items(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	page, err := s.d.Service.Items(r.Context(), r.PathValue("id"), service.ItemsQuery{
		Kind:       domain.ContentKind(qs.Get("kind")),
		CategoryID: qs.Get("category"),
		Search:     qs.Get("q"),
		Offset:     atoi(qs.Get("offset")),
		Limit:      atoi(qs.Get("limit")),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if page.Items == nil {
		page.Items = []domain.Item{}
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) seriesInfo(w http.ResponseWriter, r *http.Request) {
	details, err := s.d.Service.SeriesInfo(r.Context(), r.PathValue("id"), r.PathValue("seriesId"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if details.Seasons == nil {
		details.Seasons = []domain.Season{}
	}
	for i := range details.Seasons {
		if details.Seasons[i].Episodes == nil {
			details.Seasons[i].Episodes = []domain.Episode{}
		}
	}
	writeJSON(w, http.StatusOK, details)
}

type playRequest struct {
	Kind domain.ContentKind `json:"kind"`
	Item string             `json:"item"`
}

func (s *server) play(w http.ResponseWriter, r *http.Request) {
	var req playRequest
	if !decode(w, r, &req) {
		return
	}
	st, err := s.d.Service.Play(r.Context(), r.PathValue("id"), req.Kind, req.Item)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url": s.d.Sealer.SealURL(st.URL),
		"hls": req.Kind == domain.Live || isHLSURL(st.URL),
	})
}

func isHLSURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
}

// ---- TV casting (DLNA) ----

func (s *server) listTVs(w http.ResponseWriter, r *http.Request) {
	tvs, err := s.d.Cast.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if tvs == nil {
		tvs = []domain.TV{}
	}
	writeJSON(w, http.StatusOK, tvs)
}

func (s *server) discoverTVs(w http.ResponseWriter, r *http.Request) {
	res, err := s.d.Cast.Discover(r.Context(), s.subnetHint(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if res.TVs == nil {
		res.TVs = []domain.TV{}
	}
	writeJSON(w, http.StatusOK, res)
}

type addTVRequest struct {
	Address string `json:"address"`
}

func (s *server) addTV(w http.ResponseWriter, r *http.Request) {
	var req addTVRequest
	if !decode(w, r, &req) {
		return
	}
	tv, err := s.d.Cast.Add(r.Context(), req.Address)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, tv)
}

func (s *server) deleteTV(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Cast.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type castPlayRequest struct {
	PlaylistID string             `json:"playlistId"`
	Kind       domain.ContentKind `json:"kind"`
	Item       string             `json:"item"`
	Title      string             `json:"title"`
}

func (s *server) castPlay(w http.ResponseWriter, r *http.Request) {
	var req castPlayRequest
	if !decode(w, r, &req) {
		return
	}
	tv, err := s.d.Cast.Play(r.Context(), r.PathValue("id"), service.CastInput{
		PlaylistID: req.PlaylistID,
		Kind:       req.Kind,
		ItemID:     req.Item,
		Title:      req.Title,
		BaseURL:    s.publicBaseURL(r),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tv": tv})
}

func (s *server) castPause(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Cast.Pause(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) castResume(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Cast.Resume(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) castStop(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Cast.Stop(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) castStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.Cast.Status(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type volumeRequest struct {
	Volume *int `json:"volume,omitempty"`
	Delta  int  `json:"delta,omitempty"`
}

func (s *server) castVolume(w http.ResponseWriter, r *http.Request) {
	var req volumeRequest
	if !decode(w, r, &req) {
		return
	}
	vol, err := s.d.Cast.SetVolume(r.Context(), r.PathValue("id"), req.Volume, req.Delta)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"volume": vol})
}

type muteRequest struct {
	Muted bool `json:"muted"`
}

func (s *server) castMute(w http.ResponseWriter, r *http.Request) {
	var req muteRequest
	if !decode(w, r, &req) {
		return
	}
	if err := s.d.Cast.SetMute(r.Context(), r.PathValue("id"), req.Muted); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"muted": req.Muted})
}

func (s *server) publicBaseURL(r *http.Request) string {
	if s.d.PublicURL != "" {
		return s.d.PublicURL
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	// If accessed by LAN hostname (e.g. raspberrypi:8088), resolve it to a private
	// IPv4 address when possible because many Smart TVs cannot resolve mDNS names.
	h, port, err := net.SplitHostPort(host)
	if err != nil {
		h, port = host, ""
	}
	if h != "" && net.ParseIP(h) == nil && !strings.EqualFold(h, "localhost") {
		if ips, err := net.LookupIP(h); err == nil {
			for _, ip := range ips {
				if v4 := ip.To4(); v4 != nil && v4.IsPrivate() {
					if port != "" {
						host = net.JoinHostPort(v4.String(), port)
					} else {
						host = v4.String()
					}
					break
				}
			}
		}
	}
	return scheme + "://" + host
}

func (s *server) subnetHint(r *http.Request) string {
	candidates := make([]string, 0, 3)
	if s.d.PublicURL != "" {
		if u, err := url.Parse(s.d.PublicURL); err == nil && u.Hostname() != "" {
			candidates = append(candidates, u.Hostname())
		}
	}
	if h := hostOnly(r.Host); h != "" {
		candidates = append(candidates, h)
	}
	if h := hostOnly(r.RemoteAddr); h != "" {
		candidates = append(candidates, h)
	}
	for _, c := range candidates {
		if ip := net.ParseIP(c); ip != nil {
			if v4 := ip.To4(); v4 != nil && v4.IsPrivate() && !v4.IsLoopback() {
				return v4.String()
			}
		}
	}
	for _, c := range candidates {
		if net.ParseIP(c) == nil && !strings.EqualFold(c, "localhost") {
			if ips, err := net.LookupIP(c); err == nil {
				for _, ip := range ips {
					if v4 := ip.To4(); v4 != nil && v4.IsPrivate() && !v4.IsLoopback() {
						return v4.String()
					}
				}
			}
		}
	}
	return ""
}

func hostOnly(addr string) string {
	if addr == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// fail maps domain errors to HTTP statuses with user-facing messages.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "Não encontrado.")
	case errors.Is(err, domain.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrUpstream):
		s.d.Log.Warn("upstream error", "path", r.URL.Path, "err", err)
		if strings.HasPrefix(r.URL.Path, "/api/tvs") {
			if strings.Contains(err.Error(), "UPnP 701") {
				writeError(w, http.StatusConflict, "Ação não disponível no estado atual da TV.")
				return
			}
			if strings.Contains(err.Error(), "UPnP 716") {
				writeError(w, http.StatusBadGateway, "A TV não conseguiu acessar o stream. Verifique se o endereço do servidor é alcançável pela TV.")
				return
			}
			writeError(w, http.StatusBadGateway, "A TV não respondeu como esperado. Verifique se ela está ligada na mesma rede.")
			return
		}
		writeError(w, http.StatusBadGateway, "O provedor não respondeu como esperado. Tente de novo em instantes.")
	default:
		s.d.Log.Error("internal error", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "Erro interno.")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "JSON inválido.")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// ---- middlewares ----

func basicAuth(next http.Handler, user, pass string) http.Handler {
	if user == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /healthz stays open for Docker healthchecks; /stream/ and /live/ are already
		// authenticated by an expiring AES-GCM token so DLNA TVs can fetch them
		// without HTTP Basic Auth.
		if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/stream/") || strings.HasPrefix(r.URL.Path, "/live/") {
			next.ServeHTTP(w, r)
			return
		}
		u, p, ok := r.BasicAuth()
		if !ok ||
			subtle.ConstantTimeCompare([]byte(u), []byte(user)) != 1 ||
			subtle.ConstantTimeCompare([]byte(p), []byte(pass)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="ondatv", charset="UTF-8"`)
			http.Error(w, "Autenticação necessária", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the real writer (flush, deadlines).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func logRequests(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		path := r.URL.Path
		if len(path) > 8 && path[:8] == "/stream/" {
			path = "/stream/…" // tokens are long and not useful in logs
		} else if len(path) > 6 && path[:6] == "/live/" {
			path = "/live/…"
		}
		log.Debug("request", "method", r.Method, "path", path, "status", rec.status, "dur", time.Since(start).Round(time.Millisecond))
	})
}

func recoverPanics(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				log.Error("panic in handler", "path", r.URL.Path, "panic", v)
				writeError(w, http.StatusInternalServerError, "Erro interno.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
