// Package config reads the server configuration from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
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

	// MasterKeyFile holds the key that seals repository passwords. Back it up
	// apart from the data: without it the backups cannot be decrypted.
	MasterKeyFile string
	// LibraryDir holds plain storage: files kept as they are, one folder per
	// user and device. It can be on another disk than DataDir.
	LibraryDir string
	// LibraryDisplayDir is LibraryDir as the owner sees it, shown in the app
	// (in Docker, the host folder mounted there). Defaults to LibraryDir.
	LibraryDisplayDir string
	// MaxFileSize is the largest single file accepted by browser uploads (0: no limit).
	MaxFileSize int64
	// StagingQuota bounds the bytes one user may have waiting in uploads (0: no limit).
	StagingQuota int64
	// MinFreeSpace is kept free on the data disk; uploads that would eat into it are refused.
	MinFreeSpace int64
	// UploadTTL is how long an upload stays open before its files are discarded.
	UploadTTL time.Duration
	// RequireMFA blocks users without two-factor authentication from everything
	// except setting it up.
	RequireMFA bool
	// ADBBin is the adb program the server uses to see Android phones on the Wi-Fi.
	ADBBin string
	// RcloneBin copies cloud accounts (iCloud, Google Drive…); cloud backups are off when it is missing.
	RcloneBin string
	// FFmpegBin, FFprobeBin and HeifConvertBin draw thumbnails of videos and
	// HEIC photos and read their details; without them those files show an icon.
	FFmpegBin, FFprobeBin, HeifConvertBin string
	// AndroidWiFi turns on finding paired Android phones on the home network.
	// It needs the server on the LAN itself (Docker host networking) for mDNS.
	AndroidWiFi bool
	// AgentDir holds the desktop agent builds offered for download ("" or a
	// missing folder: none are offered).
	AgentDir string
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
	c.MasterKeyFile = env("WUB_MASTER_KEY_FILE", filepath.Join(c.DataDir, "master.key"))
	c.LibraryDir = env("WUB_LIBRARY_DIR", filepath.Join(c.DataDir, "library"))
	c.LibraryDisplayDir = env("WUB_LIBRARY_DISPLAY_DIR", c.LibraryDir)
	c.ADBBin = env("WUB_ADB_BIN", "adb")
	c.RcloneBin = env("WUB_RCLONE_BIN", "rclone")
	c.FFmpegBin = env("WUB_FFMPEG_BIN", "ffmpeg")
	c.FFprobeBin = env("WUB_FFPROBE_BIN", "ffprobe")
	c.HeifConvertBin = env("WUB_HEIF_CONVERT_BIN", "heif-convert")
	switch v := env("WUB_ANDROID_WIFI", "on"); v {
	case "on", "true", "1":
		c.AndroidWiFi = true
	case "off", "false", "0":
	default:
		return c, fmt.Errorf("WUB_ANDROID_WIFI must be on or off")
	}
	c.AgentDir = env("WUB_AGENT_DIR", "/usr/local/share/wub-agent")
	for _, v := range []struct {
		name, def string
		dst       *int64
	}{
		{"WUB_MAX_FILE_SIZE", "50GiB", &c.MaxFileSize},
		{"WUB_STAGING_QUOTA", "100GiB", &c.StagingQuota},
		{"WUB_MIN_FREE_SPACE", "2GiB", &c.MinFreeSpace},
	} {
		if *v.dst, err = ParseSize(env(v.name, v.def)); err != nil {
			return c, fmt.Errorf("%s: %w", v.name, err)
		}
	}
	if c.RequireMFA, err = strconv.ParseBool(env("WUB_REQUIRE_MFA", "false")); err != nil {
		return c, fmt.Errorf("WUB_REQUIRE_MFA must be true or false")
	}
	if c.UploadTTL, err = time.ParseDuration(env("WUB_UPLOAD_TTL", "48h")); err != nil || c.UploadTTL <= 0 {
		return c, fmt.Errorf("WUB_UPLOAD_TTL must be a positive duration such as 48h")
	}
	return c, nil
}

// ParseSize reads a byte count such as "1048576", "500MiB", "50GiB" or "2TB".
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	units := []struct {
		suffix string
		mult   int64
	}{
		{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10},
		{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"KB", 1e3}, {"B", 1},
	}
	mult := int64(1)
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			s, mult = strings.TrimSpace(strings.TrimSuffix(s, u.suffix)), u.mult
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || (n > 0 && mult > math.MaxInt64/n) {
		return 0, fmt.Errorf("must be a size such as 500MiB or 50GiB")
	}
	return n * mult, nil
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
