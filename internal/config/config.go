// Package config reads and validates the process configuration.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
)

// Config is the validated configuration.
type Config struct {
	Addr                 string
	DataDir              string
	AuthUser             string
	AuthPass             string
	PublicURL            string
	LogLevel             slog.Level
	AllowPrivateUpstream bool
	LiveRelay            bool
	RelayBufferMB        int
}

// Load reads the configuration through getenv (usually os.Getenv).
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		Addr:          valueOr(getenv("IPTV_ADDR"), ":8088"),
		DataDir:       valueOr(getenv("IPTV_DATA_DIR"), "/data"),
		AuthUser:      getenv("IPTV_AUTH_USER"),
		AuthPass:      getenv("IPTV_AUTH_PASS"),
		PublicURL:     strings.TrimSpace(getenv("IPTV_PUBLIC_URL")),
		LiveRelay:     true,
		RelayBufferMB: 2,
	}
	if (c.AuthUser == "") != (c.AuthPass == "") {
		return Config{}, errors.New("IPTV_AUTH_USER and IPTV_AUTH_PASS must be set together")
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return Config{}, errors.New("IPTV_PUBLIC_URL must be a valid http(s) URL (e.g. http://192.168.1.17:8088)")
		}
		c.PublicURL = strings.TrimRight(u.String(), "/")
	}
	if err := c.LogLevel.UnmarshalText([]byte(valueOr(getenv("IPTV_LOG_LEVEL"), "info"))); err != nil {
		return Config{}, fmt.Errorf("IPTV_LOG_LEVEL: %w", err)
	}
	switch strings.ToLower(getenv("IPTV_ALLOW_PRIVATE_UPSTREAM")) {
	case "", "0", "false":
	case "1", "true":
		c.AllowPrivateUpstream = true
	default:
		return Config{}, errors.New("IPTV_ALLOW_PRIVATE_UPSTREAM must be true or false")
	}
	switch strings.ToLower(strings.TrimSpace(getenv("IPTV_LIVE_RELAY"))) {
	case "", "1", "true":
		c.LiveRelay = true
	case "0", "false":
		c.LiveRelay = false
	default:
		return Config{}, errors.New("IPTV_LIVE_RELAY must be true or false")
	}
	if raw := strings.TrimSpace(getenv("IPTV_RELAY_BUFFER_MB")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 8 {
			return Config{}, errors.New("IPTV_RELAY_BUFFER_MB must be an integer between 1 and 8")
		}
		c.RelayBufferMB = n
	}
	return c, nil
}

func valueOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
