// Package config loads runtime configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"time"
)

// Config holds every setting the API needs at startup.
type Config struct {
	HTTPAddr        string
	DatabaseURL     string
	LogLevel        slog.Level
	ShutdownTimeout time.Duration
	// MediaDir holds one HLS folder per item: {MediaDir}/{item_id}/master.m3u8.
	MediaDir string
	// FFmpegPath is the ffmpeg binary used by the transcoder.
	FFmpegPath string
	// FFprobePath is the ffprobe binary the transcoder reads tags and
	// duration with.
	FFprobePath string
	// MediaSecret signs media URLs. Only the API needs it; it checks the
	// length at startup.
	MediaSecret string
	// MediaURLTTL is how long a signed media URL works.
	MediaURLTTL time.Duration
	// DownloadURLTTL is how long the URLs for an offline download work. It is
	// longer than MediaURLTTL so a whole song downloads on a slow network.
	DownloadURLTTL time.Duration
	// PublicBaseURL is where clients reach the API; media URLs are built on it.
	PublicBaseURL string
	// CORSAllowedOrigins are the browser origins (scheme://host[:port]) that
	// may call the JSON API: the web build of the client.
	CORSAllowedOrigins []string
}

// Load reads the configuration from the process environment.
func Load() (Config, error) {
	return load(os.Getenv)
}

// load is split out so tests can inject a fake environment.
func load(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr:        valueOr(getenv("HTTP_ADDR"), ":8080"),
		DatabaseURL:     getenv("DATABASE_URL"),
		LogLevel:        slog.LevelInfo,
		ShutdownTimeout: 10 * time.Second,
		MediaDir:        valueOr(getenv("MEDIA_DIR"), "./media"),
		FFmpegPath:      valueOr(getenv("FFMPEG_PATH"), "ffmpeg"),
		FFprobePath:     valueOr(getenv("FFPROBE_PATH"), "ffprobe"),
		MediaSecret:     getenv("MEDIA_SECRET"),
		MediaURLTTL:     time.Hour,
		DownloadURLTTL:  6 * time.Hour,
		PublicBaseURL:   valueOr(getenv("PUBLIC_BASE_URL"), "http://localhost:8080"),
		// The Expo dev server serves the web build on port 8081.
		CORSAllowedOrigins: []string{"http://localhost:8081"},
	}

	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("config: DATABASE_URL is required")
	}

	if v := getenv("LOG_LEVEL"); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("config: invalid LOG_LEVEL %q: %w", v, err)
		}
	}

	if v := getenv("SHUTDOWN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("config: invalid SHUTDOWN_TIMEOUT %q", v)
		}
		cfg.ShutdownTimeout = d
	}

	if v := getenv("MEDIA_URL_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("config: invalid MEDIA_URL_TTL %q", v)
		}
		cfg.MediaURLTTL = d
	}

	if v := getenv("DOWNLOAD_URL_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("config: invalid DOWNLOAD_URL_TTL %q", v)
		}
		cfg.DownloadURLTTL = d
	}

	if v := getenv("CORS_ALLOWED_ORIGINS"); v != "" {
		origins, err := parseOrigins(v)
		if err != nil {
			return Config{}, err
		}
		cfg.CORSAllowedOrigins = origins
	}

	return cfg, nil
}

// parseOrigins reads a comma-separated list of origins. Each one must look
// exactly like a browser's Origin header, or it would never match: scheme and
// host in lowercase, no path, and no port when it is the scheme's default.
func parseOrigins(v string) ([]string, error) {
	var origins []string
	for o := range strings.SplitSeq(v, ",") {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			u.String() != u.Scheme+"://"+u.Host || o != strings.ToLower(o) || hasDefaultPort(u) {
			return nil, fmt.Errorf("config: invalid CORS_ALLOWED_ORIGINS entry %q (want it as browsers send it: "+
				"lowercase scheme://host[:port], with no port 80 for http or 443 for https)", o)
		}
		origins = append(origins, o)
	}
	if len(origins) == 0 {
		return nil, fmt.Errorf("config: CORS_ALLOWED_ORIGINS %q lists no origin", v)
	}
	return origins, nil
}

func hasDefaultPort(u *url.URL) bool {
	return (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443")
}

func valueOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
