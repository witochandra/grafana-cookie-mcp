package prom

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/witochandra/ai-agent/grafana-mcp/internal/grafana"
)

// Registry is the lookup table the MCP tools use to resolve a datasource
// name to a configured Client. Construct via NewRegistryFromGrafana.
type Registry struct {
	byName map[string]*Client
	order  []string
}

// DatasourceInfo is the safe-to-show summary of one datasource. URLs and
// auth material never appear here.
type DatasourceInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ErrUnknownDatasource is returned by Get when the requested datasource is
// not registered. It carries the available names so the LLM can recover.
type ErrUnknownDatasource struct {
	Requested string
	Available []string
}

func (e *ErrUnknownDatasource) Error() string {
	if len(e.Available) == 0 {
		return fmt.Sprintf("unknown datasource %q (no datasources configured)", e.Requested)
	}
	return fmt.Sprintf("unknown datasource %q (available: %s)", e.Requested, strings.Join(e.Available, ", "))
}

// Names returns the registered datasource names in alphabetical order.
func (r *Registry) Names() []string {
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

// Len reports how many datasources are registered.
func (r *Registry) Len() int { return len(r.order) }

// Get returns the client for the given datasource, or an *ErrUnknownDatasource
// listing the available names when not found.
func (r *Registry) Get(name string) (*Client, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("datasource name is required")
	}
	c, ok := r.byName[name]
	if !ok {
		return nil, &ErrUnknownDatasource{Requested: name, Available: r.Names()}
	}
	return c, nil
}

// List returns a summary of every registered datasource. Order matches Names.
func (r *Registry) List() []DatasourceInfo {
	out := make([]DatasourceInfo, 0, len(r.order))
	for _, name := range r.order {
		c := r.byName[name]
		out = append(out, DatasourceInfo{Name: c.Name(), Description: c.Description()})
	}
	return out
}

// promDatasourceTypes is the allow-list of Grafana datasource type strings
// that NewRegistryFromGrafana treats as "Prometheus-compatible". Plain
// `prometheus` covers OSS, Grafana Cloud, and Grafana Mimir; the AWS
// managed variant has its own type string.
var promDatasourceTypes = map[string]struct{}{
	"prometheus":                          {},
	"grafana-amazonprometheus-datasource": {},
}

// NewRegistryFromGrafana auto-discovers the user's Prometheus datasources
// via the Grafana HTTP API and constructs one Client per datasource. All
// clients share the gclient's http.Client (so its cookie jar serves them
// all and any rotated Set-Cookie responses extend the session for every
// downstream call) plus its X-Grafana-Org-Id header, if any.
//
// include/exclude are case-sensitive glob lists (the only wildcard is `*`)
// applied to datasource names. Empty include = "everything"; empty
// exclude = "nothing dropped". Type filtering is unconditional and uses
// promDatasourceTypes above.
//
// Returns an error if no Prometheus-typed datasources survive both filters.
func NewRegistryFromGrafana(ctx context.Context, gc *grafana.Client, timeout time.Duration, include, exclude []string) (*Registry, error) {
	if gc == nil {
		return nil, errors.New("prom: grafana client is required")
	}
	all, err := gc.ListDatasources(ctx)
	if err != nil {
		return nil, fmt.Errorf("prom: list grafana datasources: %w", err)
	}

	hc := gc.HTTPClient()
	headers := gc.Headers()

	r := &Registry{byName: make(map[string]*Client, len(all))}
	for _, ds := range all {
		if _, ok := promDatasourceTypes[ds.Type]; !ok {
			continue
		}
		if len(include) > 0 && !grafana.AnyGlobMatch(ds.Name, include) {
			continue
		}
		if grafana.AnyGlobMatch(ds.Name, exclude) {
			continue
		}
		if _, dup := r.byName[ds.Name]; dup {
			return nil, fmt.Errorf("prom: duplicate datasource name %q from Grafana", ds.Name)
		}
		c, err := NewClient(ClientOptions{
			Name:        ds.Name,
			Description: fmt.Sprintf("prometheus via Grafana (uid=%s)", ds.UID),
			BaseURL:     gc.ProxyBaseURL(ds.UID),
			Headers:     headers,
			HTTPClient:  hc,
			Timeout:     timeout,
		})
		if err != nil {
			return nil, fmt.Errorf("prom: build client for %q: %w", ds.Name, err)
		}
		r.byName[ds.Name] = c
		r.order = append(r.order, ds.Name)
	}

	if len(r.order) == 0 {
		return nil, errors.New("prom: no Prometheus datasources matched after filtering (check GRAFANA_DATASOURCE_INCLUDE/_EXCLUDE)")
	}
	sort.Strings(r.order)
	return r, nil
}
