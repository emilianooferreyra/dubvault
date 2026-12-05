// Package config loads runtime configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"strconv"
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

// parseOrigins reads a comma-separated list of origins. Each one must be
// written exactly as a browser sends it in the Origin header, or it would
// never match (see isBrowserOrigin).
func parseOrigins(v string) ([]string, error) {
	var origins []string
	for o := range strings.SplitSeq(v, ",") {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if !isBrowserOrigin(o) {
			return nil, fmt.Errorf("config: invalid CORS_ALLOWED_ORIGINS entry %q (write it as browsers send it: "+
				"lowercase http(s)://host[:port], an ASCII host (punycode for other letters), "+
				"no port 80 for http or 443 for https, nothing after the host)", o)
		}
		origins = append(origins, o)
	}
	if len(origins) == 0 {
		return nil, fmt.Errorf("config: CORS_ALLOWED_ORIGINS %q lists no origin", v)
	}
	return origins, nil
}

// isBrowserOrigin reports whether o is already in the form browsers serialize
// an origin to: scheme://host[:port] in lowercase, the host in ASCII, IP
// addresses in their shortest form, and the port in plain digits, left out
// when it is the scheme's default.
func isBrowserOrigin(o string) bool {
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	// Anything else in o (a path, a query, a fragment, user info, an empty
	// port) or an uppercase letter makes it differ from the rebuilt origin.
	host, port := u.Hostname(), u.Port()
	rebuilt := u.Scheme + "://" + u.Host
	if port == "" && strings.HasSuffix(u.Host, ":") || o != rebuilt || o != strings.ToLower(o) {
		return false
	}
	for _, c := range []byte(host) {
		if c >= 0x80 {
			return false
		}
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port ||
			(u.Scheme == "http" && n == 80) || (u.Scheme == "https" && n == 443) {
			return false
		}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Is4() {
			return addr.String() == host
		}
		return addr.Zone() == "" && ipv6Serialization(addr.As16()) == host
	}
	// Browsers read a host whose last label is a number as an IPv4 address
	// and rewrite it (127.1 becomes 127.0.0.1), so it must parse above.
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	last := labels[len(labels)-1]
	return !isNumericLabel(last)
}

// ipv6Serialization writes an IPv6 address the way browsers do (the URL
// Standard): pieces in lowercase hex, the first longest run of two or more
// zero pieces as "::". Go's netip writes IPv4-mapped addresses as a.b.c.d
// instead, so its String cannot be used.
func ipv6Serialization(a [16]byte) string {
	var pieces [8]uint16
	for i := range pieces {
		pieces[i] = uint16(a[2*i])<<8 | uint16(a[2*i+1])
	}
	compress, longest := -1, 1
	for i := 0; i < len(pieces); {
		if pieces[i] != 0 {
			i++
			continue
		}
		j := i
		for j < len(pieces) && pieces[j] == 0 {
			j++
		}
		if j-i > longest {
			compress, longest = i, j-i
		}
		i = j
	}

	var b strings.Builder
	ignoreZero := false
	for i, p := range pieces {
		if ignoreZero && p == 0 {
			continue
		}
		ignoreZero = false
		if i == compress {
			if i == 0 {
				b.WriteString("::")
			} else {
				b.WriteString(":")
			}
			ignoreZero = true
			continue
		}
		b.WriteString(strconv.FormatUint(uint64(p), 16))
		if i != len(pieces)-1 {
			b.WriteString(":")
		}
	}
	return b.String()
}

func isNumericLabel(l string) bool {
	if strings.HasPrefix(l, "0x") {
		return true
	}
	return l != "" && strings.Trim(l, "0123456789") == ""
}

func valueOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
