// Package grafana wires this MCP server into a Grafana instance using a
// browser session cookie. The caller passes the raw Cookie request header
// (as copied from DevTools), and we attach every name=value pair to an
// http.CookieJar scoped to the Grafana host. This keeps oauth2-proxy
// multi-chunk sessions (_oauth2_proxy_0, _oauth2_proxy_1, ...) intact.
package grafana

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
)

// NewCookieJar parses a raw Cookie header value (e.g. copied from a
// browser's DevTools > Network panel) and returns an http.CookieJar
// pre-populated with every cookie, scoped to grafanaURL's host.
func NewCookieJar(header string, grafanaURL *url.URL) (http.CookieJar, error) {
	if grafanaURL == nil {
		return nil, errors.New("grafana: url is required to scope cookies")
	}
	header = strings.TrimSpace(header)
	if header == "" {
		return nil, errors.New("grafana: cookie header is empty")
	}
	cookies, err := http.ParseCookie(header)
	if err != nil {
		return nil, fmt.Errorf("grafana: parse cookie header: %w", err)
	}
	if len(cookies) == 0 {
		return nil, errors.New("grafana: no cookies parsed from header")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("grafana: cookiejar: %w", err)
	}
	jar.SetCookies(grafanaURL, cookies)
	return jar, nil
}
