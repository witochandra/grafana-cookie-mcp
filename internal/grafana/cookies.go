// Package grafana wires this MCP server into a Grafana instance using a
// browser session cookie. It loads cookies from a Netscape-format
// cookies.txt file (the de-facto export format that open-source browser
// extensions emit), so the server can reuse whatever auth path the
// browser uses — including oauth2-proxy session cookies that get split
// into multiple `_oauth2_proxy_N` chunks because the encoded payload
// exceeds the cookie size limit.
package grafana

import (
	"bufio"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// LoadCookieJar reads a Netscape-format cookies.txt file and returns an
// http.CookieJar populated with the cookies whose domain matches the given
// (pre-parsed) Grafana URL's host. Cookies for other hosts in the file
// (e.g. Google auth flows) are deliberately dropped so we don't ship them
// with every request.
//
// The Netscape format is one cookie per tab-separated line:
//
//	domain  flag  path  secure  expiration  name  value
//
// Comment lines start with `#`. Firefox prefixes HttpOnly cookies with the
// special `#HttpOnly_` token; we strip that and treat them as normal
// cookies (the jar enforces HttpOnly only on incoming Set-Cookies, not on
// the outbound side that matters here).
func LoadCookieJar(path string, grafanaURL *url.URL) (http.CookieJar, error) {
	if grafanaURL == nil {
		return nil, errors.New("grafana: url is required to scope cookies")
	}

	cookies, err := readNetscapeCookies(path)
	if err != nil {
		return nil, err
	}

	scoped := filterCookiesForHost(cookies, grafanaURL.Hostname())
	if len(scoped) == 0 {
		return nil, fmt.Errorf("grafana: no cookies in %s match host %q", path, grafanaURL.Hostname())
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("grafana: cookiejar: %w", err)
	}
	jar.SetCookies(grafanaURL, scoped)
	return jar, nil
}

// readNetscapeCookies parses a Netscape cookies.txt file into a slice of
// http.Cookie. Malformed lines are skipped silently — browsers emit the
// occasional oddity, and a strict parser would just be more brittle.
func readNetscapeCookies(path string) ([]*http.Cookie, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("grafana: read cookies %s: %w", path, err)
	}
	defer f.Close()

	var out []*http.Cookie
	sc := bufio.NewScanner(f)
	// Cookie values can be long (especially encoded OAuth tokens); raise
	// the scanner buffer well past the 64 KiB default.
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for sc.Scan() {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if rest, ok := strings.CutPrefix(trimmed, "#HttpOnly_"); ok {
				line = rest
			} else {
				continue
			}
		}

		fields := strings.Split(line, "\t")
		if len(fields) < 7 {
			continue
		}
		domain := strings.TrimSpace(fields[0])
		path := strings.TrimSpace(fields[2])
		secure := strings.EqualFold(strings.TrimSpace(fields[3]), "TRUE")
		expiresRaw := strings.TrimSpace(fields[4])
		name := strings.TrimSpace(fields[5])
		value := fields[6]
		if name == "" || domain == "" {
			continue
		}

		c := &http.Cookie{ //nolint:gosec // outbound cookie reconstructed from Netscape file
			Name:   name,
			Value:  value,
			Domain: strings.TrimPrefix(domain, "."),
			Path:   path,
			Secure: secure,
		}
		if expiresRaw != "" && expiresRaw != "0" {
			if ts, err := strconv.ParseInt(expiresRaw, 10, 64); err == nil && ts > 0 {
				c.Expires = time.Unix(ts, 0)
			}
		}
		out = append(out, c)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("grafana: scan cookies %s: %w", path, err)
	}
	return out, nil
}

// filterCookiesForHost keeps only cookies whose Domain attribute matches
// the given host (exact or parent-domain match — the same rules the
// browser applies). This stops Google or other foreign cookies from
// accidentally being attached to every Grafana request.
func filterCookiesForHost(cookies []*http.Cookie, host string) []*http.Cookie {
	host = strings.ToLower(strings.TrimSpace(host))
	var out []*http.Cookie
	for _, c := range cookies {
		d := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
		if d == "" {
			continue
		}
		if d == host || strings.HasSuffix(host, "."+d) {
			out = append(out, c)
		}
	}
	return out
}
