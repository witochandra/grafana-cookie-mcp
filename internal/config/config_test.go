package config

import (
	"errors"
	"os"
	"testing"
)

func TestLoad_RequiresGrafanaURL(t *testing.T) {
	resetEnv(t)
	if _, err := Load(); !errors.Is(err, ErrMissingGrafanaURL) {
		t.Fatalf("err = %v, want ErrMissingGrafanaURL", err)
	}
}

func TestLoad_RequiresCookie(t *testing.T) {
	resetEnv(t)
	t.Setenv("GRAFANA_URL", "https://grafana.example.com")
	if _, err := Load(); !errors.Is(err, ErrMissingCookie) {
		t.Fatalf("err = %v, want ErrMissingCookie", err)
	}
}

func TestLoad_RejectsBadURL(t *testing.T) {
	resetEnv(t)
	t.Setenv("GRAFANA_URL", "grafana.example.com")
	t.Setenv("GRAFANA_COOKIE", "grafana_session=abc")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for URL with no scheme/host")
	}
}

func TestLoad_HappyPath(t *testing.T) {
	resetEnv(t)
	t.Setenv("GRAFANA_URL", "https://grafana.example.com/graph")
	t.Setenv("GRAFANA_COOKIE", "  _oauth2_proxy_0=aaa; grafana_session=ccc  ")
	t.Setenv("GRAFANA_ORG_ID", "  7  ")
	t.Setenv("GRAFANA_DATASOURCE_INCLUDE", " prod-* , staging-orders ")
	t.Setenv("GRAFANA_DATASOURCE_EXCLUDE", "*-canary")
	t.Setenv("PROM_TIMEOUT", "5s")
	t.Setenv("PROM_DEFAULT_RANGE", "30m")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if got := cfg.URL.String(); got != "https://grafana.example.com/graph" {
		t.Errorf("URL = %s", got)
	}
	if cfg.Cookie != "_oauth2_proxy_0=aaa; grafana_session=ccc" {
		t.Errorf("Cookie = %q (whitespace not trimmed)", cfg.Cookie)
	}
	if cfg.OrgID != "7" {
		t.Errorf("OrgID = %q (whitespace not trimmed)", cfg.OrgID)
	}
	if want := []string{"prod-*", "staging-orders"}; !equalSlice(cfg.DsInclude, want) {
		t.Errorf("DsInclude = %v, want %v", cfg.DsInclude, want)
	}
	if want := []string{"*-canary"}; !equalSlice(cfg.DsExclude, want) {
		t.Errorf("DsExclude = %v, want %v", cfg.DsExclude, want)
	}
	if cfg.Timeout.String() != "5s" {
		t.Errorf("Timeout = %s", cfg.Timeout)
	}
	if cfg.DefaultRange.String() != "30m0s" {
		t.Errorf("DefaultRange = %s", cfg.DefaultRange)
	}
}

func TestLoad_DefaultsApplied(t *testing.T) {
	resetEnv(t)
	t.Setenv("GRAFANA_URL", "https://grafana.example.com")
	t.Setenv("GRAFANA_COOKIE", "grafana_session=abc")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Timeout.String() != "30s" {
		t.Errorf("default Timeout = %s", cfg.Timeout)
	}
	if cfg.DefaultRange.String() != "1h0m0s" {
		t.Errorf("default DefaultRange = %s", cfg.DefaultRange)
	}
}

func resetEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"GRAFANA_URL", "GRAFANA_COOKIE", "GRAFANA_ORG_ID",
		"GRAFANA_DATASOURCE_INCLUDE", "GRAFANA_DATASOURCE_EXCLUDE",
		"PROM_TIMEOUT", "PROM_DEFAULT_RANGE",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func equalSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
