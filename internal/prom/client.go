// Package prom provides a small typed HTTP client for the Prometheus-style
// query API plus a Registry that holds one client per configured datasource.
// It targets the standard request/response shape but lets the caller specify
// the full base URL (including any API prefix), so it works against vanilla
// Prometheus (/api/v1) and gateways with a custom prefix such as
// /api/datasources/uid/<uid>/resources/api/v1 (Grafana proxy).
package prom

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

// Client speaks one Prometheus-compatible HTTP API. baseURL must already
// include the prefix that precedes the API verbs (e.g. ".../api/v1" or
// ".../resources/api/v1"); each method appends a fixed suffix to it.
type Client struct {
	name         string
	description  string
	baseURL      string
	extraHeaders http.Header
	http         *http.Client
	timeout      time.Duration
}

// ClientOptions configures a Client.
type ClientOptions struct {
	Name        string
	Description string
	BaseURL     string
	Headers     map[string]string
	Timeout     time.Duration
	HTTPClient  *http.Client
}

// NewClient builds a Client from already-validated options. Token-based
// auth is intentionally absent: this MCP server only authenticates via
// the shared http.Client.Jar populated from the GRAFANA_COOKIE header.
func NewClient(opts ClientOptions) (*Client, error) {
	if strings.TrimSpace(opts.Name) == "" {
		return nil, errors.New("prom: client name is required")
	}
	if strings.TrimSpace(opts.BaseURL) == "" {
		return nil, fmt.Errorf("prom %q: base URL is required", opts.Name)
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: timeout}
	}
	headers := http.Header{}
	for k, v := range opts.Headers {
		headers.Set(k, v)
	}
	return &Client{
		name:         opts.Name,
		description:  opts.Description,
		baseURL:      strings.TrimRight(opts.BaseURL, "/"),
		extraHeaders: headers,
		http:         hc,
		timeout:      timeout,
	}, nil
}

// Name returns the datasource identifier this client was constructed with.
func (c *Client) Name() string { return c.name }

// Description returns the human-readable description, if any.
func (c *Client) Description() string { return c.description }

// Timeout returns the per-request timeout for this client.
func (c *Client) Timeout() time.Duration { return c.timeout }

// APIError carries an error returned by the Prometheus API itself (HTTP 2xx
// with status="error", or any non-2xx response that the server populated
// with errorType/error fields).
type APIError struct {
	StatusCode int
	ErrorType  string
	Message    string
}

func (e *APIError) Error() string {
	switch {
	case e.ErrorType != "" && e.Message != "":
		return fmt.Sprintf("prom api: %s (%s, http %d)", e.Message, e.ErrorType, e.StatusCode)
	case e.Message != "":
		return fmt.Sprintf("prom api: %s (http %d)", e.Message, e.StatusCode)
	default:
		return fmt.Sprintf("prom api: http %d", e.StatusCode)
	}
}

// InstantQuery executes a PromQL expression at a single point in time. If
// ts is zero the server evaluates at "now".
func (c *Client) InstantQuery(ctx context.Context, expr string, ts time.Time) (QueryResult, error) {
	params := url.Values{}
	params.Set("query", expr)
	if !ts.IsZero() {
		params.Set("time", FormatPromTime(ts))
	}
	if c.timeout > 0 {
		params.Set("timeout", c.timeout.String())
	}
	env, err := c.do(ctx, "/query", params)
	if err != nil {
		return QueryResult{}, err
	}
	return parseQueryResult(env.Data, env.Warnings)
}

// RangeQuery executes a PromQL expression over [start, end] with the given
// resolution step.
func (c *Client) RangeQuery(ctx context.Context, expr string, start, end time.Time, step time.Duration) (QueryResult, error) {
	if start.IsZero() || end.IsZero() {
		return QueryResult{}, errors.New("prom: start and end are required for range query")
	}
	if !end.After(start) {
		return QueryResult{}, fmt.Errorf("prom: end (%s) must be after start (%s)", end, start)
	}
	if step <= 0 {
		return QueryResult{}, errors.New("prom: step must be positive")
	}
	params := url.Values{}
	params.Set("query", expr)
	params.Set("start", FormatPromTime(start))
	params.Set("end", FormatPromTime(end))
	params.Set("step", formatStep(step))
	if c.timeout > 0 {
		params.Set("timeout", c.timeout.String())
	}
	env, err := c.do(ctx, "/query_range", params)
	if err != nil {
		return QueryResult{}, err
	}
	return parseQueryResult(env.Data, env.Warnings)
}

// LabelNames returns the set of label keys, optionally filtered by series
// matchers and time bounds.
func (c *Client) LabelNames(ctx context.Context, matchers []string, start, end time.Time) ([]string, error) {
	params := timeBoundedParams(matchers, start, end)
	env, err := c.do(ctx, "/labels", params)
	if err != nil {
		return nil, err
	}
	var out []string
	if err := json.Unmarshal(env.Data, &out); err != nil {
		return nil, fmt.Errorf("prom labels: %w", err)
	}
	return out, nil
}

// LabelValues returns the distinct values for the given label key.
func (c *Client) LabelValues(ctx context.Context, name string, matchers []string, start, end time.Time) ([]string, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("prom: label name is required")
	}
	params := timeBoundedParams(matchers, start, end)
	env, err := c.do(ctx, "/label/"+url.PathEscape(name)+"/values", params)
	if err != nil {
		return nil, err
	}
	var out []string
	if err := json.Unmarshal(env.Data, &out); err != nil {
		return nil, fmt.Errorf("prom label values: %w", err)
	}
	return out, nil
}

// Series enumerates the series matching the given matchers.
func (c *Client) Series(ctx context.Context, matchers []string, start, end time.Time) ([]map[string]string, error) {
	if len(matchers) == 0 {
		return nil, errors.New("prom: at least one matcher is required for series")
	}
	params := timeBoundedParams(matchers, start, end)
	env, err := c.do(ctx, "/series", params)
	if err != nil {
		return nil, err
	}
	var out []map[string]string
	if err := json.Unmarshal(env.Data, &out); err != nil {
		return nil, fmt.Errorf("prom series: %w", err)
	}
	return out, nil
}

func timeBoundedParams(matchers []string, start, end time.Time) url.Values {
	params := url.Values{}
	for _, m := range matchers {
		if strings.TrimSpace(m) != "" {
			params.Add("match[]", m)
		}
	}
	if !start.IsZero() {
		params.Set("start", FormatPromTime(start))
	}
	if !end.IsZero() {
		params.Set("end", FormatPromTime(end))
	}
	return params
}

// do performs a single GET request to baseURL+suffix and decodes the envelope.
// Non-2xx responses still attempt to parse a Prometheus error envelope so the
// returned *APIError carries the server's reason when available.
func (c *Client) do(ctx context.Context, suffix string, params url.Values) (*envelope, error) {
	u := c.baseURL + suffix
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("prom: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	for k, vs := range c.extraHeaders {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("prom GET %s: %w", suffix, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("prom: read body: %w", err)
	}

	var env envelope
	if len(body) > 0 {
		if jerr := json.Unmarshal(body, &env); jerr != nil {
			if resp.StatusCode/100 != 2 {
				return nil, &APIError{StatusCode: resp.StatusCode, Message: strings.TrimSpace(string(body))}
			}
			return nil, fmt.Errorf("prom: decode envelope: %w", jerr)
		}
	}

	if resp.StatusCode/100 != 2 || env.Status == "error" {
		return nil, &APIError{
			StatusCode: resp.StatusCode,
			ErrorType:  env.ErrorType,
			Message:    env.Error,
		}
	}
	if env.Status != "success" {
		return nil, fmt.Errorf("prom: unexpected status %q", env.Status)
	}
	return &env, nil
}

// formatStep renders a step duration the way Prometheus accepts on the wire:
// integer seconds when possible (e.g. "15s") to avoid float noise.
func formatStep(d time.Duration) string {
	if d <= 0 {
		return "1s"
	}
	if d%time.Second == 0 {
		return fmt.Sprintf("%ds", int64(d/time.Second))
	}
	return d.String()
}
