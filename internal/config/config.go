// Package config loads and validates the runtime configuration for the
// grafana-mcp server. The server only supports Grafana cookie auth, so the
// surface here is a strict subset of the parent ai-agent's config: just
// the GRAFANA_* and PROM_* knobs needed to talk to Grafana and Prometheus
// through the datasource-proxy API.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// ErrMissingGrafanaURL is returned when GRAFANA_URL is not set.
var ErrMissingGrafanaURL = errors.New("GRAFANA_URL is not set")

// ErrMissingCookiesFile is returned when GRAFANA_COOKIES_FILE is not set.
var ErrMissingCookiesFile = errors.New("GRAFANA_COOKIES_FILE is not set")

// Config is the fully-resolved configuration. Every field has been
// validated by the time Load() returns.
type Config struct {
	URL          *url.URL
	CookiesFile  string
	OrgID        string
	DsInclude    []string
	DsExclude    []string
	Timeout      time.Duration
	DefaultRange time.Duration
}

// configEnv is the env.Parse target. Mirrors Config but with env tags and
// raw value types; promoted to Config inside Load().
type configEnv struct {
	URL          *url.URL      `env:"GRAFANA_URL"`
	CookiesFile  string        `env:"GRAFANA_COOKIES_FILE"`
	OrgID        string        `env:"GRAFANA_ORG_ID"`
	DsInclude    []string      `env:"GRAFANA_DATASOURCE_INCLUDE" envSeparator:","`
	DsExclude    []string      `env:"GRAFANA_DATASOURCE_EXCLUDE" envSeparator:","`
	Timeout      time.Duration `env:"PROM_TIMEOUT"               envDefault:"30s"`
	DefaultRange time.Duration `env:"PROM_DEFAULT_RANGE"         envDefault:"1h"`
}

// Load reads configuration from environment variables, applies defaults,
// and validates every field. Sentinel errors are returned for the most
// common misconfigurations so main() can surface friendly messages.
func Load() (Config, error) {
	var raw configEnv
	if err := env.Parse(&raw); err != nil {
		return Config{}, err
	}

	raw.CookiesFile = strings.TrimSpace(raw.CookiesFile)
	raw.OrgID = strings.TrimSpace(raw.OrgID)
	raw.DsInclude = trimEach(raw.DsInclude)
	raw.DsExclude = trimEach(raw.DsExclude)

	if raw.URL == nil {
		return Config{}, ErrMissingGrafanaURL
	}
	if raw.URL.Scheme == "" || raw.URL.Host == "" {
		return Config{}, fmt.Errorf("invalid GRAFANA_URL %q (need scheme and host, e.g. https://grafana.example.com)", raw.URL.String())
	}
	if raw.CookiesFile == "" {
		return Config{}, ErrMissingCookiesFile
	}
	if _, err := os.Stat(raw.CookiesFile); err != nil {
		return Config{}, fmt.Errorf("GRAFANA_COOKIES_FILE %q: %w", raw.CookiesFile, err)
	}
	if raw.Timeout <= 0 {
		return Config{}, fmt.Errorf("PROM_TIMEOUT must be positive, got %s", raw.Timeout)
	}
	if raw.DefaultRange <= 0 {
		return Config{}, fmt.Errorf("PROM_DEFAULT_RANGE must be positive, got %s", raw.DefaultRange)
	}

	// Identical field set / order — direct conversion saves the field-by-field
	// copy without losing the configEnv-only struct tags (struct tags are
	// ignored for type conversion).
	return Config(raw), nil
}

// trimEach trims whitespace around each element and drops empty entries.
// Returns nil for an empty input so downstream code can range over it
// without an extra check.
func trimEach(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}
