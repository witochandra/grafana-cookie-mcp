package mcptools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/witochandra/grafana-cookie-mcp/internal/prom"
)

// Limits used by the range and series tools. Tuned to keep tool output
// within sensible token bounds for an MCP client's context window.
const (
	defaultMaxRangePoints  = 500
	defaultMaxRangeSeries  = 20
	defaultRangeTailPoints = 5
	defaultMetricNameLimit = 200
	defaultLabelValueLimit = 200
	defaultSeriesLimit     = 50
)

// Register wires every tool exposed by this MCP server onto s. The
// registry is captured by each handler closure; defaultRange is forwarded
// to the tools that need a fallback time window when the LLM omits one.
func Register(s *server.MCPServer, registry *prom.Registry, defaultRange time.Duration) {
	registerListDatasources(s, registry)
	registerPromQLInstant(s, registry)
	registerPromQLRange(s, registry, defaultRange)
	registerListMetricNames(s, registry, defaultRange)
	registerListLabelNames(s, registry, defaultRange)
	registerListLabelValues(s, registry, defaultRange)
	registerFindSeries(s, registry, defaultRange)
}

// ----- list_datasources --------------------------------------------------

func registerListDatasources(s *server.MCPServer, registry *prom.Registry) {
	tool := mcp.NewTool("list_datasources",
		mcp.WithDescription(
			"List the Prometheus datasources this server can query. Returns each datasource's "+
				"name and a short description of what metrics it covers. Call this first so subsequent "+
				"metric tools can be invoked with a valid `datasource` argument."),
	)
	s.AddTool(tool, func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if registry == nil {
			return mcp.NewToolResultError("prom registry is not wired"), nil
		}
		infos := registry.List()
		if len(infos) == 0 {
			return mcp.NewToolResultText("(no datasources configured)"), nil
		}
		var b strings.Builder
		for i, info := range infos {
			if i > 0 {
				b.WriteByte('\n')
			}
			if info.Description != "" {
				fmt.Fprintf(&b, "- %s: %s", info.Name, info.Description)
			} else {
				fmt.Fprintf(&b, "- %s", info.Name)
			}
		}
		return mcp.NewToolResultText(b.String()), nil
	})
}

// ----- promql_instant_query ----------------------------------------------

func registerPromQLInstant(s *server.MCPServer, registry *prom.Registry) {
	tool := mcp.NewTool("promql_instant_query",
		mcp.WithDescription(
			"Evaluate a PromQL expression at a single point in time. Returns one line per "+
				"resulting series with its labels and value. Use this for current state checks (e.g. "+
				"\"what's the CPU usage right now?\"). The `datasource` argument is required; call "+
				"list_datasources first if unsure. `time` accepts RFC3339, unix seconds, or now[-+]<dur> "+
				"(default: now)."),
		mcp.WithString("datasource", mcp.Required(), mcp.Description("Datasource name. See list_datasources.")),
		mcp.WithString("query", mcp.Required(), mcp.Description("PromQL expression to evaluate.")),
		mcp.WithString("time", mcp.Description("Evaluation time. RFC3339, unix seconds, or now[-+]<dur>. Defaults to now.")),
	)
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ds, err := req.RequireString("datasource")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		query, err := req.RequireString("query")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if strings.TrimSpace(query) == "" {
			return mcp.NewToolResultError("query is required"), nil
		}
		client, err := resolveClient(registry, ds)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		var ts time.Time
		if t := req.GetString("time", ""); t != "" {
			ts, err = prom.ParseTime(t, nil)
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
		}
		res, err := client.InstantQuery(ctx, query, ts)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultText(renderInstantResult(res)), nil
	})
}

// ----- promql_range_query ------------------------------------------------

func registerPromQLRange(s *server.MCPServer, registry *prom.Registry, defaultRange time.Duration) {
	tool := mcp.NewTool("promql_range_query",
		mcp.WithDescription(
			"Evaluate a PromQL expression over a time range. Returns a per-series summary "+
				"(count/min/max/avg/last) plus the most recent few points. Defaults: end=now, "+
				"start=now-<default range>, step auto-picked so the response stays small. Use this "+
				"to see how a metric evolved (e.g. \"CPU over the last hour\"). The `datasource` "+
				"argument is required; call list_datasources first if unsure."),
		mcp.WithString("datasource", mcp.Required(), mcp.Description("Datasource name. See list_datasources.")),
		mcp.WithString("query", mcp.Required(), mcp.Description("PromQL expression to evaluate over the range.")),
		mcp.WithString("start", mcp.Description("Range start. RFC3339, unix seconds, or now[-+]<dur>. Defaults to (end - default range).")),
		mcp.WithString("end", mcp.Description("Range end. RFC3339, unix seconds, or now[-+]<dur>. Defaults to now.")),
		mcp.WithString("step", mcp.Description("Step duration (e.g. \"15s\", \"1m\"). Defaults to a value that keeps point count bounded.")),
	)
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ds, err := req.RequireString("datasource")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		query, err := req.RequireString("query")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if strings.TrimSpace(query) == "" {
			return mcp.NewToolResultError("query is required"), nil
		}
		client, err := resolveClient(registry, ds)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		end := time.Now()
		if v := req.GetString("end", ""); v != "" {
			end, err = prom.ParseTime(v, nil)
			if err != nil {
				return mcp.NewToolResultError(fmt.Errorf("end: %w", err).Error()), nil
			}
		}
		span := defaultRange
		if span <= 0 {
			span = time.Hour
		}
		start := end.Add(-span)
		if v := req.GetString("start", ""); v != "" {
			start, err = prom.ParseTime(v, nil)
			if err != nil {
				return mcp.NewToolResultError(fmt.Errorf("start: %w", err).Error()), nil
			}
		}
		if !end.After(start) {
			return mcp.NewToolResultErrorf("end (%s) must be after start (%s)", end, start), nil
		}

		step, err := resolveStep(req.GetString("step", ""), start, end, defaultMaxRangePoints)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		res, err := client.RangeQuery(ctx, query, start, end, step)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return mcp.NewToolResultText(renderRangeResult(res, start, end, step, defaultMaxRangeSeries, defaultRangeTailPoints)), nil
	})
}

// ----- list_metric_names -------------------------------------------------

func registerListMetricNames(s *server.MCPServer, registry *prom.Registry, defaultRange time.Duration) {
	tool := mcp.NewTool("list_metric_names",
		mcp.WithDescription(
			"List metric names available in a Prometheus datasource. Optionally filter to "+
				"names that appear in series matching a label matcher (e.g. {application=\"meal_scheduler\"}). "+
				"The `datasource` argument is required."),
		mcp.WithString("datasource", mcp.Required(), mcp.Description("Datasource name. See list_datasources.")),
		mcp.WithString("matcher", mcp.Description("Optional series matcher to restrict the metric set (e.g. {job=\"node\"}).")),
		mcp.WithNumber("limit", mcp.Description("Maximum names to return. Defaults to 200.")),
	)
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ds, err := req.RequireString("datasource")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		client, err := resolveClient(registry, ds)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		limit := req.GetInt("limit", 0)
		if limit <= 0 {
			limit = defaultMetricNameLimit
		}

		var matchers []string
		var start, end time.Time
		if m := strings.TrimSpace(req.GetString("matcher", "")); m != "" {
			matchers = []string{m}
			end = time.Now()
			span := defaultRange
			if span <= 0 {
				span = time.Hour
			}
			start = end.Add(-span)
		}
		names, err := client.LabelValues(ctx, "__name__", matchers, start, end)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if len(names) == 0 {
			return mcp.NewToolResultText("(no metrics)"), nil
		}

		total := len(names)
		shown := min(total, limit)
		var b strings.Builder
		fmt.Fprintf(&b, "%d metric names (showing %d):\n", total, shown)
		for i := range shown {
			fmt.Fprintf(&b, "  %s\n", names[i])
		}
		if shown < total {
			fmt.Fprintf(&b, "(%d more truncated; pass a matcher or raise limit to see more)\n", total-shown)
		}
		return mcp.NewToolResultText(strings.TrimRight(b.String(), "\n")), nil
	})
}

// ----- list_label_names --------------------------------------------------

func registerListLabelNames(s *server.MCPServer, registry *prom.Registry, defaultRange time.Duration) {
	tool := mcp.NewTool("list_label_names",
		mcp.WithDescription(
			"List label keys present in a Prometheus datasource. Optionally restrict to labels "+
				"that appear on series matching a matcher. The `datasource` argument is required."),
		mcp.WithString("datasource", mcp.Required(), mcp.Description("Datasource name. See list_datasources.")),
		mcp.WithString("matcher", mcp.Description("Optional series matcher (e.g. {job=\"node\"}).")),
		mcp.WithString("start", mcp.Description("Optional range start. Defaults to (end - default range) when matcher is set.")),
		mcp.WithString("end", mcp.Description("Optional range end. Defaults to now when matcher is set.")),
	)
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ds, err := req.RequireString("datasource")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		client, err := resolveClient(registry, ds)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		matchers, start, end, err := parseDiscoveryWindow(
			req.GetString("matcher", ""),
			req.GetString("start", ""),
			req.GetString("end", ""),
			defaultRange,
		)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		names, err := client.LabelNames(ctx, matchers, start, end)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if len(names) == 0 {
			return mcp.NewToolResultText("(no labels)"), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d label names:\n", len(names))
		for _, n := range names {
			fmt.Fprintf(&b, "  %s\n", n)
		}
		return mcp.NewToolResultText(strings.TrimRight(b.String(), "\n")), nil
	})
}

// ----- list_label_values -------------------------------------------------

func registerListLabelValues(s *server.MCPServer, registry *prom.Registry, defaultRange time.Duration) {
	tool := mcp.NewTool("list_label_values",
		mcp.WithDescription(
			"List the distinct values observed for a label. Optionally restrict to series matching "+
				"a matcher. Useful for discovering tenants, instances, services, environments. The "+
				"`datasource` and `label` arguments are required."),
		mcp.WithString("datasource", mcp.Required(), mcp.Description("Datasource name. See list_datasources.")),
		mcp.WithString("label", mcp.Required(), mcp.Description("Label key whose values you want.")),
		mcp.WithString("matcher", mcp.Description("Optional series matcher (e.g. {job=\"node\"}).")),
		mcp.WithString("start", mcp.Description("Optional range start. Defaults to (end - default range) when matcher is set.")),
		mcp.WithString("end", mcp.Description("Optional range end. Defaults to now when matcher is set.")),
		mcp.WithNumber("limit", mcp.Description("Maximum values to return. Defaults to 200.")),
	)
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ds, err := req.RequireString("datasource")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		label, err := req.RequireString("label")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if strings.TrimSpace(label) == "" {
			return mcp.NewToolResultError("label is required"), nil
		}
		client, err := resolveClient(registry, ds)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		matchers, start, end, err := parseDiscoveryWindow(
			req.GetString("matcher", ""),
			req.GetString("start", ""),
			req.GetString("end", ""),
			defaultRange,
		)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		values, err := client.LabelValues(ctx, label, matchers, start, end)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if len(values) == 0 {
			return mcp.NewToolResultText("(no values)"), nil
		}
		limit := req.GetInt("limit", 0)
		if limit <= 0 {
			limit = defaultLabelValueLimit
		}
		total := len(values)
		shown := min(total, limit)
		var b strings.Builder
		fmt.Fprintf(&b, "%s: %d values (showing %d):\n", label, total, shown)
		for i := range shown {
			fmt.Fprintf(&b, "  %s\n", values[i])
		}
		if shown < total {
			fmt.Fprintf(&b, "(%d more truncated; raise limit to see more)\n", total-shown)
		}
		return mcp.NewToolResultText(strings.TrimRight(b.String(), "\n")), nil
	})
}

// ----- find_series -------------------------------------------------------

func registerFindSeries(s *server.MCPServer, registry *prom.Registry, defaultRange time.Duration) {
	tool := mcp.NewTool("find_series",
		mcp.WithDescription(
			"Find the time-series in a Prometheus datasource that match any of the given "+
				"matchers. Returns one labelset per series. Use this to discover what labels are "+
				"populated before writing a focused PromQL expression, or to estimate cardinality. "+
				"The `datasource` and `matchers` arguments are required. Defaults: start=now-<default "+
				"range>, end=now."),
		mcp.WithString("datasource", mcp.Required(), mcp.Description("Datasource name. See list_datasources.")),
		mcp.WithArray("matchers",
			mcp.Required(),
			mcp.Description("One or more PromQL series matchers, e.g. [\"node_cpu_seconds_total{job=\\\"node\\\"}\"]."),
			mcp.WithStringItems(),
			mcp.MinItems(1),
		),
		mcp.WithString("start", mcp.Description("Optional range start. Defaults to (end - default range).")),
		mcp.WithString("end", mcp.Description("Optional range end. Defaults to now.")),
		mcp.WithNumber("limit", mcp.Description("Maximum series to render. Defaults to 50.")),
	)
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ds, err := req.RequireString("datasource")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		raw, err := req.RequireStringSlice("matchers")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		cleaned := make([]string, 0, len(raw))
		for _, m := range raw {
			if t := strings.TrimSpace(m); t != "" {
				cleaned = append(cleaned, t)
			}
		}
		if len(cleaned) == 0 {
			return mcp.NewToolResultError(errors.New("at least one matcher is required").Error()), nil
		}
		client, err := resolveClient(registry, ds)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		end := time.Now()
		if v := req.GetString("end", ""); v != "" {
			end, err = prom.ParseTime(v, nil)
			if err != nil {
				return mcp.NewToolResultError(fmt.Errorf("end: %w", err).Error()), nil
			}
		}
		span := defaultRange
		if span <= 0 {
			span = time.Hour
		}
		start := end.Add(-span)
		if v := req.GetString("start", ""); v != "" {
			start, err = prom.ParseTime(v, nil)
			if err != nil {
				return mcp.NewToolResultError(fmt.Errorf("start: %w", err).Error()), nil
			}
		}

		rows, err := client.Series(ctx, cleaned, start, end)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if len(rows) == 0 {
			return mcp.NewToolResultText("(no series)"), nil
		}

		limit := req.GetInt("limit", 0)
		if limit <= 0 {
			limit = defaultSeriesLimit
		}

		sort.Slice(rows, func(i, j int) bool {
			if rows[i]["__name__"] != rows[j]["__name__"] {
				return rows[i]["__name__"] < rows[j]["__name__"]
			}
			return formatLabels(rows[i]) < formatLabels(rows[j])
		})

		total := len(rows)
		shown := min(total, limit)

		var b strings.Builder
		fmt.Fprintf(&b, "%d series (showing %d):\n", total, shown)
		for i := range shown {
			fmt.Fprintf(&b, "  %s%s\n", metricName(rows[i]), formatLabels(rows[i]))
		}
		if shown < total {
			fmt.Fprintf(&b, "(%d more truncated; tighten matchers or raise limit)\n", total-shown)
		}
		return mcp.NewToolResultText(strings.TrimRight(b.String(), "\n")), nil
	})
}
