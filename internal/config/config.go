// Package config reads the server configuration from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Listen        string
	PublicURL     *url.URL
	DataDir       string
	ResticBin     string
	Workers       int
	TrustProxy    bool
	SessionTTL    time.Duration
	LogLevel      slog.Level
	MaxLoginFails int
}

// Load reads WUB_* variables. Every variable has a default suited to running in Docker.
func Load() (Config, error) {
	c := Config{
		Listen:        env("WUB_LISTEN", ":8080"),
		DataDir:       env("WUB_DATA_DIR", "/data"),
		ResticBin:     env("WUB_RESTIC_BIN", "restic"),
		MaxLoginFails: 5,
	}
	raw := env("WUB_PUBLIC_URL", "http://localhost:8080")
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return c, fmt.Errorf("WUB_PUBLIC_URL must be an absolute http(s) URL, got %q", raw)
	}
	c.PublicURL = u

	if c.Workers, err = strconv.Atoi(env("WUB_WORKERS", "2")); err != nil || c.Workers < 1 {
		return c, fmt.Errorf("WUB_WORKERS must be a positive integer")
	}
	if c.TrustProxy, err = strconv.ParseBool(env("WUB_TRUST_PROXY_HEADERS", "false")); err != nil {
		return c, fmt.Errorf("WUB_TRUST_PROXY_HEADERS must be true or false")
	}
	if c.SessionTTL, err = time.ParseDuration(env("WUB_SESSION_TTL", "720h")); err != nil || c.SessionTTL <= 0 {
		return c, fmt.Errorf("WUB_SESSION_TTL must be a positive duration such as 720h")
	}
	if err := c.LogLevel.UnmarshalText([]byte(env("WUB_LOG_LEVEL", "info"))); err != nil {
		return c, fmt.Errorf("WUB_LOG_LEVEL must be debug, info, warn or error")
	}
	return c, nil
}

// SecureCookies reports whether cookies must carry the Secure flag.
func (c Config) SecureCookies() bool { return c.PublicURL.Scheme == "https" }

// Origin is the value browsers send in the Origin header for this site.
func (c Config) Origin() string { return c.PublicURL.Scheme + "://" + c.PublicURL.Host }

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}
