package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client talks to a single Grafana instance over HTTP using cookie-based
// auth from a shared http.Client.Jar. Construct via NewClient. The same
// http.Client is reused for the per-datasource prom.Clients we build later
// in prom.NewRegistryFromGrafana, so any rotated Set-Cookie responses
// extend the session lifetime for all downstream requests.
type Client struct {
	baseURL string
	orgID   string
	http    *http.Client
}

// User is the safe-to-log subset of /api/user we read at startup to confirm
// the cookies are valid.
type User struct {
	ID    int    `json:"id"`
	Login string `json:"login"`
	Email string `json:"email"`
	OrgID int    `json:"orgId"`
}

// Datasource is the subset of /api/datasources we use. UID is what the
// /resources/api/v1/* paths key on; Name is the human-friendly label that
// shows up in the UI and in our list_datasources tool output.
type Datasource struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// ErrInvalidSession is the typed error WhoAmI returns when the cookies are
// expired or otherwise rejected (HTML login page, 302 to the IdP, 401).
// Callers (main.go) format it with the cookies-file path so the user knows
// where to refresh.
type ErrInvalidSession struct {
	StatusCode int
	Detail     string
}

func (e *ErrInvalidSession) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("grafana session invalid (http %d): %s", e.StatusCode, e.Detail)
	}
	return fmt.Sprintf("grafana session invalid (http %d)", e.StatusCode)
}

// NewHTTPClient builds the http.Client that grafana.Client and the
// downstream prom.Clients share. The cookie Jar carries the browser
// session forward; CheckRedirect refuses redirects so a 302 to the OAuth
// IdP (the cookie-expired path) surfaces as a typed error instead of
// silently chasing the redirect into HTML and failing later with a
// confusing JSON-parse error.
func NewHTTPClient(jar http.CookieJar, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &http.Client{
		Jar:     jar,
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// NewClient constructs a Client from a pre-parsed URL. The URL is assumed
// to already have a scheme and host (config.Load enforces that). The
// http.Client must already have its cookie Jar populated (typically via
// NewHTTPClient on a LoadCookieJar result). The orgID, when non-empty, is
// sent as the X-Grafana-Org-Id header on every request — required by
// multi-org Grafana installs that don't auto-pin the cookie's "currently
// using" org.
func NewClient(grafanaURL *url.URL, orgID string, hc *http.Client) (*Client, error) {
	if grafanaURL == nil {
		return nil, errors.New("grafana: url is required")
	}
	if hc == nil {
		return nil, errors.New("grafana: http client is required")
	}
	return &Client{
		baseURL: strings.TrimRight(grafanaURL.String(), "/"),
		orgID:   strings.TrimSpace(orgID),
		http:    hc,
	}, nil
}

// BaseURL returns the configured Grafana base, including any sub-path
// (e.g. https://grafana.example.com/graph). No trailing slash.
func (c *Client) BaseURL() string { return c.baseURL }

// HTTPClient exposes the underlying http.Client so prom.NewRegistryFromGrafana
// can reuse the same Jar across all per-datasource clients.
func (c *Client) HTTPClient() *http.Client { return c.http }

// Headers returns the headers to merge into every downstream request. The
// X-Grafana-Org-Id header is included only when the org id is non-empty;
// the map is otherwise empty (callers can hand it directly to
// prom.ClientOptions.Headers).
func (c *Client) Headers() map[string]string {
	if c.orgID == "" {
		return map[string]string{}
	}
	return map[string]string{"X-Grafana-Org-Id": c.orgID}
}

// ProxyBaseURL returns the per-datasource base URL the prom client should
// use. Centralizing this template in one place makes future deployment
// quirks (e.g. switching to /api/datasources/proxy/uid/<uid> for AWS
// Managed Grafana) a one-line change.
func (c *Client) ProxyBaseURL(uid string) string {
	return fmt.Sprintf("%s/api/datasources/uid/%s/resources/api/v1", c.baseURL, uid)
}

// WhoAmI fetches /api/user. On 2xx with a JSON body, returns the User. On
// any other shape (302 to OAuth, HTML login page, 401, etc.), returns an
// *ErrInvalidSession so callers can print a friendly "refresh your cookies"
// message instead of a noisy stack trace.
func (c *Client) WhoAmI(ctx context.Context) (User, error) {
	status, body, err := c.doGET(ctx, "/api/user")
	if err != nil {
		return User{}, err
	}
	if status/100 != 2 {
		return User{}, &ErrInvalidSession{StatusCode: status, Detail: oneLine(body)}
	}
	if looksLikeHTML(body) {
		return User{}, &ErrInvalidSession{StatusCode: status, Detail: "got HTML response (oauth2-proxy login page)"}
	}
	var u User
	if err := json.Unmarshal(body, &u); err != nil {
		return User{}, fmt.Errorf("grafana: parse /api/user: %w", err)
	}
	return u, nil
}

// ListDatasources fetches /api/datasources and returns the slim shape we
// actually need (UID, Name, Type). Any non-2xx response is wrapped as an
// *ErrInvalidSession so cookie-expired mid-session also surfaces clearly.
func (c *Client) ListDatasources(ctx context.Context) ([]Datasource, error) {
	status, body, err := c.doGET(ctx, "/api/datasources")
	if err != nil {
		return nil, err
	}
	if status/100 != 2 {
		return nil, &ErrInvalidSession{StatusCode: status, Detail: oneLine(body)}
	}
	var out []Datasource
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("grafana: parse /api/datasources: %w", err)
	}
	return out, nil
}

// doGET is the shared request helper. The shared http.Client is configured
// to refuse redirects (see NewHTTPClient), so a 302 to accounts.google.com
// (the cookie-expired path) surfaces as a 302 status rather than silently
// chasing the OAuth redirect into HTML.
//
// Returns (status, body, err); the response body is fully drained and
// closed before this function returns, so callers don't have to worry
// about response lifetimes.
func (c *Client) doGET(ctx context.Context, suffix string) (int, []byte, error) {
	u := c.baseURL + suffix
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return 0, nil, fmt.Errorf("grafana: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if c.orgID != "" {
		req.Header.Set("X-Grafana-Org-Id", c.orgID)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("grafana GET %s: %w", suffix, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("grafana: read body: %w", err)
	}
	return resp.StatusCode, body, nil
}

// looksLikeHTML reports whether the response body's first bytes resemble
// HTML — used to detect oauth2-proxy login pages disguised as 200s.
func looksLikeHTML(body []byte) bool {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return false
	}
	lc := strings.ToLower(trimmed)
	return strings.HasPrefix(lc, "<!doctype html") || strings.HasPrefix(lc, "<html")
}

// oneLine collapses a body to a single short line for inclusion in error
// messages — so an HTML page or a JSON error doesn't blow up the terminal.
func oneLine(body []byte) string {
	s := strings.TrimSpace(string(body))
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}
