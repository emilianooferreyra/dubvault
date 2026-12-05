package config

import (
	"log/slog"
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
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.HTTPAddr != ":9000" || cfg.LogLevel != slog.LevelDebug || cfg.ShutdownTimeout != 3*time.Second ||
		cfg.MediaDir != "/srv/media" || cfg.FFmpegPath != "/opt/bin/ffmpeg" || cfg.FFprobePath != "/opt/bin/ffprobe" ||
		cfg.MediaSecret != "s3cret" || cfg.MediaURLTTL != 15*time.Minute || cfg.DownloadURLTTL != 2*time.Hour || cfg.PublicBaseURL != "https://api.example.com" {
		t.Errorf("overrides not applied: %+v", cfg)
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
	}
	for name, vars := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := load(env(vars)); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}
