package mcptools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/witochandra/ai-agent/grafana-mcp/internal/grafana"
	"github.com/witochandra/ai-agent/grafana-mcp/internal/prom"
)

// setup spins up a fake Grafana that serves /api/datasources plus the
// per-datasource Prometheus proxy paths. The handler arg is consulted for
// the per-datasource Prometheus calls so each test can shape its own
// response.
func setup(t *testing.T, datasources string, promHandler http.HandlerFunc) (*server.MCPServer, *prom.Registry) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			fmt.Fprint(w, datasources)
			return
		}
		if strings.Contains(r.URL.Path, "/resources/api/v1/") {
			promHandler(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(srv.URL)
	hc := grafana.NewHTTPClient(jar, time.Second)
	gc, err := grafana.NewClient(u, "", hc)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := prom.NewRegistryFromGrafana(context.Background(), gc, time.Second, nil, nil)
	if err != nil {
		t.Fatalf("NewRegistryFromGrafana: %v", err)
	}

	mcpSrv := server.NewMCPServer("test", "0.0.0", server.WithToolCapabilities(true))
	Register(mcpSrv, registry, time.Hour)
	return mcpSrv, registry
}

// callTool invokes one tool against the in-process MCP server and returns
// the rendered text. `arguments` is encoded into the JSON-RPC payload.
func callTool(t *testing.T, srv *server.MCPServer, name string, arguments map[string]any) string {
	t.Helper()
	args, err := json.Marshal(arguments)
	if err != nil {
		t.Fatal(err)
	}
	req := fmt.Appendf(nil, `{
		"jsonrpc":"2.0","id":1,"method":"tools/call",
		"params":{"name":%q,"arguments":%s}
	}`, name, string(args))

	resp := srv.HandleMessage(context.Background(), req)
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Result *mcp.CallToolResult `json:"result"`
		Error  json.RawMessage     `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("unmarshal envelope: %v\nbody: %s", err, raw)
	}
	if len(envelope.Error) > 0 {
		t.Fatalf("rpc error: %s", envelope.Error)
	}
	if envelope.Result == nil {
		t.Fatalf("no result: %s", raw)
	}
	var b strings.Builder
	for _, c := range envelope.Result.Content {
		if tc, ok := c.(mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestListDatasources(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(_ http.ResponseWriter, _ *http.Request) {})

	got := callTool(t, srv, "list_datasources", map[string]any{})
	if !strings.Contains(got, "prom-prod") {
		t.Errorf("output = %q", got)
	}
}

func TestPromQLInstant(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/query") {
				t.Errorf("path = %q", r.URL.Path)
			}
			fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[
				{"metric":{"__name__":"up","job":"x","instance":"a"},"value":[1748080800,"1"]}
			]}}`)
		})

	got := callTool(t, srv, "promql_instant_query", map[string]any{
		"datasource": "prom-prod",
		"query":      "up",
	})
	if !strings.Contains(got, "vector (1 series)") || !strings.Contains(got, `up{instance="a",job="x"}`) {
		t.Errorf("output = %q", got)
	}
}

func TestPromQLInstant_UnknownDatasource(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(_ http.ResponseWriter, _ *http.Request) {})

	got := callTool(t, srv, "promql_instant_query", map[string]any{
		"datasource": "nope",
		"query":      "up",
	})
	if !strings.Contains(got, `unknown datasource "nope"`) {
		t.Errorf("output = %q (expected unknown-datasource error)", got)
	}
}

func TestPromQLRange(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/query_range") {
				t.Errorf("path = %q", r.URL.Path)
			}
			fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[
				{"metric":{"__name__":"cpu","instance":"a"},"values":[[1,"0.1"],[2,"0.2"],[3,"0.3"]]}
			]}}`)
		})

	got := callTool(t, srv, "promql_range_query", map[string]any{
		"datasource": "prom-prod",
		"query":      "rate(cpu[1m])",
		"start":      "now-5m",
		"end":        "now",
	})
	if !strings.Contains(got, "1 series (showing 1)") || !strings.Contains(got, "n=3") {
		t.Errorf("output = %q", got)
	}
}

func TestListMetricNames(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/label/__name__/values") {
				t.Errorf("path = %q", r.URL.Path)
			}
			fmt.Fprint(w, `{"status":"success","data":["up","cpu_seconds_total","memory_bytes"]}`)
		})

	got := callTool(t, srv, "list_metric_names", map[string]any{
		"datasource": "prom-prod",
	})
	if !strings.Contains(got, "3 metric names") || !strings.Contains(got, "cpu_seconds_total") {
		t.Errorf("output = %q", got)
	}
}

func TestListLabelNames(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"status":"success","data":["job","instance","application"]}`)
		})

	got := callTool(t, srv, "list_label_names", map[string]any{
		"datasource": "prom-prod",
	})
	if !strings.Contains(got, "3 label names") || !strings.Contains(got, "application") {
		t.Errorf("output = %q", got)
	}
}

func TestListLabelValues(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/label/job/values") {
				t.Errorf("path = %q", r.URL.Path)
			}
			fmt.Fprint(w, `{"status":"success","data":["a","b","c"]}`)
		})

	got := callTool(t, srv, "list_label_values", map[string]any{
		"datasource": "prom-prod",
		"label":      "job",
	})
	if !strings.Contains(got, "job: 3 values") || !strings.Contains(got, "a") {
		t.Errorf("output = %q", got)
	}
}

func TestFindSeries(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/series") {
				t.Errorf("path = %q", r.URL.Path)
			}
			fmt.Fprint(w, `{"status":"success","data":[
				{"__name__":"up","job":"x","instance":"a"},
				{"__name__":"up","job":"x","instance":"b"}
			]}`)
		})

	got := callTool(t, srv, "find_series", map[string]any{
		"datasource": "prom-prod",
		"matchers":   []string{`{job="x"}`},
	})
	if !strings.Contains(got, "2 series (showing 2)") || !strings.Contains(got, `up{instance="a",job="x"}`) {
		t.Errorf("output = %q", got)
	}
}

func TestPromQLInstant_RequiresQuery(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(_ http.ResponseWriter, _ *http.Request) {})

	got := callTool(t, srv, "promql_instant_query", map[string]any{
		"datasource": "prom-prod",
		"query":      "   ",
	})
	if !strings.Contains(got, "query is required") {
		t.Errorf("output = %q", got)
	}
}

func TestFindSeries_RequiresMatchers(t *testing.T) {
	srv, _ := setup(t,
		`[{"uid":"a","name":"prom-prod","type":"prometheus"}]`,
		func(_ http.ResponseWriter, _ *http.Request) {})

	got := callTool(t, srv, "find_series", map[string]any{
		"datasource": "prom-prod",
		"matchers":   []string{"   "},
	})
	if !strings.Contains(got, "at least one matcher is required") {
		t.Errorf("output = %q", got)
	}
}
