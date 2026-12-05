package config

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(env(map[string]string{"DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want info", cfg.LogLevel)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 10s", cfg.ShutdownTimeout)
	}
	if cfg.MediaURLTTL != time.Hour || cfg.PublicBaseURL != "http://localhost:8080" || cfg.MediaSecret != "" {
		t.Errorf("MediaURLTTL = %v, PublicBaseURL = %q, MediaSecret set = %v; want 1h, http://localhost:8080, unset",
			cfg.MediaURLTTL, cfg.PublicBaseURL, cfg.MediaSecret != "")
	}
	if cfg.DownloadURLTTL != 6*time.Hour {
		t.Errorf("DownloadURLTTL = %v, want 6h", cfg.DownloadURLTTL)
	}
	// The Expo dev server serves the web build on port 8081.
	if !slices.Equal(cfg.CORSAllowedOrigins, []string{"http://localhost:8081"}) {
		t.Errorf("CORSAllowedOrigins = %q, want [http://localhost:8081]", cfg.CORSAllowedOrigins)
	}
	if cfg.MediaDir != "./media" || cfg.FFmpegPath != "ffmpeg" || cfg.FFprobePath != "ffprobe" {
		t.Errorf("MediaDir = %q, FFmpegPath = %q, FFprobePath = %q; want ./media, ffmpeg, ffprobe",
			cfg.MediaDir, cfg.FFmpegPath, cfg.FFprobePath)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := load(env(map[string]string{
		"DATABASE_URL":     "postgres://x",
		"HTTP_ADDR":        ":9000",
		"LOG_LEVEL":        "debug",
		"SHUTDOWN_TIMEOUT": "3s",
		"MEDIA_DIR":        "/srv/media",
		"FFMPEG_PATH":      "/opt/bin/ffmpeg",
		"FFPROBE_PATH":     "/opt/bin/ffprobe",
		"MEDIA_SECRET":     "s3cret",
		"MEDIA_URL_TTL":    "15m",
		"DOWNLOAD_URL_TTL": "2h",
		"PUBLIC_BASE_URL":  "https://api.example.com",
		// Spaces and empty entries around the commas are ignored.
		"CORS_ALLOWED_ORIGINS": " https://app.example.com, ,http://localhost:19006 ",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.HTTPAddr != ":9000" || cfg.LogLevel != slog.LevelDebug || cfg.ShutdownTimeout != 3*time.Second ||
		cfg.MediaDir != "/srv/media" || cfg.FFmpegPath != "/opt/bin/ffmpeg" || cfg.FFprobePath != "/opt/bin/ffprobe" ||
		cfg.MediaSecret != "s3cret" || cfg.MediaURLTTL != 15*time.Minute || cfg.DownloadURLTTL != 2*time.Hour || cfg.PublicBaseURL != "https://api.example.com" ||
		!slices.Equal(cfg.CORSAllowedOrigins, []string{"https://app.example.com", "http://localhost:19006"}) {
		t.Errorf("overrides not applied: %+v", cfg)
	}
}

// Origins written the way browsers send them are accepted unchanged.
func TestLoadCORSOriginsAsBrowsersSendThem(t *testing.T) {
	want := []string{
		"http://localhost:8081",
		"https://xn--caf-dma.example",
		"http://127.0.0.1:8081",
		"http://[::1]:8081",
		// IPv4-mapped IPv6 in hex, the way browsers write it.
		"http://[::ffff:7f00:1]:8081",
		// A lone zero piece is not compressed; on a tie the first run is.
		"http://[1:0:2:3:4:5:6:7]",
		"http://[1::2:0:0:3:4]",
		"https://app.example.com:8443",
		"https://app.example.com.",
	}
	cfg, err := load(env(map[string]string{"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": strings.Join(want, ",")}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(cfg.CORSAllowedOrigins, want) {
		t.Errorf("CORSAllowedOrigins = %q, want %q", cfg.CORSAllowedOrigins, want)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"missing DATABASE_URL":      {},
		"invalid LOG_LEVEL":         {"DATABASE_URL": "postgres://x", "LOG_LEVEL": "loud"},
		"invalid SHUTDOWN_TIMEOUT":  {"DATABASE_URL": "postgres://x", "SHUTDOWN_TIMEOUT": "soon"},
		"negative SHUTDOWN_TIMEOUT": {"DATABASE_URL": "postgres://x", "SHUTDOWN_TIMEOUT": "-1s"},
		"invalid MEDIA_URL_TTL":     {"DATABASE_URL": "postgres://x", "MEDIA_URL_TTL": "later"},
		"zero MEDIA_URL_TTL":        {"DATABASE_URL": "postgres://x", "MEDIA_URL_TTL": "0s"},
		"invalid DOWNLOAD_URL_TTL":  {"DATABASE_URL": "postgres://x", "DOWNLOAD_URL_TTL": "later"},
		"zero DOWNLOAD_URL_TTL":     {"DATABASE_URL": "postgres://x", "DOWNLOAD_URL_TTL": "0s"},
		// Browsers send the origin as scheme://host[:port], with no path and no
		// trailing slash, so any other shape would never match.
		"CORS origin with a path":     {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "https://app.example.com/"},
		"CORS origin without scheme":  {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "app.example.com"},
		"CORS origin is a wildcard":   {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "*"},
		"CORS origin with ftp scheme": {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "ftp://app.example.com"},
		"CORS origins all empty":      {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": " , "},
		// Browsers lowercase the host and drop the default port, so these
		// spellings would never match the Origin header either.
		"CORS origin with uppercase host": {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "https://App.Example.com"},
		"CORS origin with port 443":       {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "https://app.example.com:443"},
		"CORS origin with port 80":        {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://app.example.com:80"},
		"CORS origin with non-ASCII host": {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "https://café.example"},
		"CORS origin with empty fragment": {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "https://app.example.com#"},
		"CORS origin with empty query":    {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "https://app.example.com?"},
		"CORS origin with user info":      {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "https://me@app.example.com"},
		"CORS origin with empty port":     {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "https://app.example.com:"},
		"CORS origin with zero-led port":  {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://localhost:08081"},
		"CORS origin with port 0":         {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://localhost:0"},
		"CORS origin with port too large": {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://localhost:65536"},
		"CORS origin with long IPv6":      {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://[0:0:0:0:0:0:0:1]:8081"},
		"CORS origin with mapped IPv4":    {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://[::ffff:127.0.0.1]:8081"},
		"CORS origin with lone zero cut":  {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://[1::2:3:4:5:6:7]"},
		"CORS origin with later run cut":  {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://[1:0:0:2::3:4]"},
		"CORS origin with IPv6 zeros":     {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://[::0001]"},
		"CORS origin with short IPv4":     {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://127.1:8081"},
		"CORS origin with IPv4 dot":       {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "http://127.0.0.1.:8081"},
		"CORS origin is null":             {"DATABASE_URL": "postgres://x", "CORS_ALLOWED_ORIGINS": "null"},
	}
	for name, vars := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := load(env(vars)); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}
