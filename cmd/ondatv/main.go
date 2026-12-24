// Command ondatv is a small self-hosted web player and manager for IPTV lists.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // lets TZ=America/Sao_Paulo work inside a scratch image

	"github.com/RafaelFernandesBR/ondatv/internal/adapter/catalog"
	"github.com/RafaelFernandesBR/ondatv/internal/adapter/dlna"
	"github.com/RafaelFernandesBR/ondatv/internal/adapter/httpclient"
	"github.com/RafaelFernandesBR/ondatv/internal/adapter/storage"
	"github.com/RafaelFernandesBR/ondatv/internal/adapter/streamproxy"
	"github.com/RafaelFernandesBR/ondatv/internal/config"
	"github.com/RafaelFernandesBR/ondatv/internal/service"
	"github.com/RafaelFernandesBR/ondatv/internal/transport/httpapi"
	"github.com/RafaelFernandesBR/ondatv/web"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe /healthz on the local server and exit")
	flag.Parse()

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:", err)
		os.Exit(2)
	}
	if *healthcheck {
		os.Exit(probe(cfg.Addr))
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	if err := run(cfg, log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(cfg config.Config, log *slog.Logger) error {
	store, err := storage.NewPlaylistStore(cfg.DataDir)
	if err != nil {
		return err
	}
	tvStore, err := storage.NewTVStore(cfg.DataDir)
	if err != nil {
		return err
	}
	key, err := streamproxy.LoadOrCreateKey(filepath.Join(cfg.DataDir, "secret.key"))
	if err != nil {
		return err
	}
	sealer, err := streamproxy.NewSealer(key, 24*time.Hour)
	if err != nil {
		return err
	}
	client := httpclient.New(cfg.AllowPrivateUpstream)
	svc := service.New(store, catalog.Factory{Client: client, DataDir: cfg.DataDir})
	castSvc := service.NewCastService(tvStore, dlna.New(log), svc, sealer)
	castSvc.SetLiveRelay(cfg.LiveRelay)

	streamHandler := streamproxy.NewHandler(sealer, client, log)
	relayHandler := streamproxy.NewRelayHandler(streamHandler, cfg.RelayBufferMB)

	handler := httpapi.New(httpapi.Deps{
		Service:     svc,
		Cast:        castSvc,
		Sealer:      sealer,
		Stream:      streamHandler,
		LiveStream:  relayHandler,
		Diagnostics: func() any { return streamHandler.Diagnostics().Snapshot() },
		Web:         web.FS,
		Log:         log,
		AuthUser:    cfg.AuthUser,
		AuthPass:    cfg.AuthPass,
		PublicURL:   cfg.PublicURL,
	})
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No WriteTimeout: streams are long-lived.
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	if cfg.AuthUser == "" {
		log.Warn("no login configured: anyone who can reach this port controls the server; set IPTV_AUTH_USER and IPTV_AUTH_PASS")
	}
	log.Info("ondatv listening", "addr", cfg.Addr, "data", cfg.DataDir, "auth", cfg.AuthUser != "")

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

// probe is used by the container HEALTHCHECK (scratch images have no curl).
func probe(addr string) int {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" {
		host = "127.0.0.1"
	}
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
