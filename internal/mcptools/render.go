// Package mcptools wires the seven Prometheus query tools onto an
// mcp-go *server.MCPServer. Each Register* function builds the tool's
// JSON schema, the matching handler, and its result renderer. Output
// is formatted as compact, LLM-friendly text so an MCP client can show
// the result to the model with minimal post-processing.
package mcptools

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/witochandra/grafana-cookie-mcp/internal/prom"
)

// resolveClient validates the datasource argument and returns the
// matching prom.Client, or a typed error formatted for the LLM.
func resolveClient(reg *prom.Registry, name string) (*prom.Client, error) {
	if reg == nil {
		return nil, errors.New("prom registry is not wired")
	}
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("datasource is required (available: %s); call list_datasources first", strings.Join(reg.Names(), ", "))
	}
	return reg.Get(name)
}

// formatLabels renders a metric's labels in the canonical
// {k="v",k="v"} form, omitting __name__ when present (it's surfaced
// separately) and sorting the remaining keys for stable output.
func formatLabels(metric map[string]string) string {
	keys := make([]string, 0, len(metric))
	for k := range metric {
		if k == "__name__" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%s=%q", k, metric[k])
	}
	b.WriteByte('}')
	return b.String()
}

// metricName returns the __name__ label if present, or "(no name)".
func metricName(metric map[string]string) string {
	if n, ok := metric["__name__"]; ok {
		return n
	}
	return "(no name)"
}

func formatValue(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func appendWarnings(b *strings.Builder, warnings []string) {
	if len(warnings) == 0 {
		return
	}
	b.WriteString("\nwarnings:\n")
	for _, w := range warnings {
		fmt.Fprintf(b, "  - %s\n", w)
	}
}

func renderInstantResult(res prom.QueryResult) string {
	var b strings.Builder
	switch res.Type {
	case prom.ResultVector:
		if len(res.Vector) == 0 {
			b.WriteString("(no series)")
			break
		}
		sort.Slice(res.Vector, func(i, j int) bool {
			a, b := res.Vector[i].Metric, res.Vector[j].Metric
			if a["__name__"] != b["__name__"] {
				return a["__name__"] < b["__name__"]
			}
			return formatLabels(a) < formatLabels(b)
		})
		fmt.Fprintf(&b, "vector (%d series):\n", len(res.Vector))
		for _, s := range res.Vector {
			fmt.Fprintf(&b, "  %s%s = %s @ %s\n",
				metricName(s.Metric),
				formatLabels(s.Metric),
				formatValue(s.Value.Value),
				time.Unix(int64(s.Value.Time), 0).UTC().Format(time.RFC3339),
			)
		}
	case prom.ResultScalar:
		fmt.Fprintf(&b, "scalar = %s @ %s\n",
			formatValue(res.Scalar.Value),
			time.Unix(int64(res.Scalar.Time), 0).UTC().Format(time.RFC3339),
		)
	case prom.ResultString:
		fmt.Fprintf(&b, "string = %q\n", res.String)
	default:
		fmt.Fprintf(&b, "unsupported result type %q", res.Type)
	}
	appendWarnings(&b, res.Warnings)
	return strings.TrimRight(b.String(), "\n")
}

type sampleStats struct {
	count    int
	min, max float64
	avg      float64
	last     float64
}

func summarize(samples []prom.Sample) sampleStats {
	if len(samples) == 0 {
		return sampleStats{}
	}
	stats := sampleStats{
		count: len(samples),
		min:   samples[0].Value,
		max:   samples[0].Value,
		last:  samples[len(samples)-1].Value,
	}
	var sum float64
	for _, s := range samples {
		if s.Value < stats.min {
			stats.min = s.Value
		}
		if s.Value > stats.max {
			stats.max = s.Value
		}
		sum += s.Value
	}
	stats.avg = sum / float64(len(samples))
	return stats
}

func renderRangeResult(res prom.QueryResult, start, end time.Time, step time.Duration, maxSeries, tailPoints int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "range %s → %s step=%s\n",
		start.UTC().Format(time.RFC3339),
		end.UTC().Format(time.RFC3339),
		step,
	)
	if res.Type != prom.ResultMatrix {
		fmt.Fprintf(&b, "unsupported result type %q\n", res.Type)
		appendWarnings(&b, res.Warnings)
		return strings.TrimRight(b.String(), "\n")
	}
	if len(res.Matrix) == 0 {
		b.WriteString("(no series)")
		appendWarnings(&b, res.Warnings)
		return strings.TrimRight(b.String(), "\n")
	}

	sort.Slice(res.Matrix, func(i, j int) bool {
		a, b := res.Matrix[i].Metric, res.Matrix[j].Metric
		if a["__name__"] != b["__name__"] {
			return a["__name__"] < b["__name__"]
		}
		return formatLabels(a) < formatLabels(b)
	})

	total := len(res.Matrix)
	shown := min(total, maxSeries)
	truncated := shown < total
	fmt.Fprintf(&b, "%d series (showing %d):\n", total, shown)

	for i := range shown {
		s := res.Matrix[i]
		stats := summarize(s.Samples)
		fmt.Fprintf(&b, "- %s%s\n", metricName(s.Metric), formatLabels(s.Metric))
		fmt.Fprintf(&b, "    n=%d min=%s max=%s avg=%s last=%s\n",
			stats.count,
			formatValue(stats.min),
			formatValue(stats.max),
			formatValue(stats.avg),
			formatValue(stats.last),
		)
		if tailPoints > 0 && len(s.Samples) > 0 {
			from := max(len(s.Samples)-tailPoints, 0)
			b.WriteString("    tail:")
			for _, p := range s.Samples[from:] {
				fmt.Fprintf(&b, " %s=%s",
					time.Unix(int64(p.Time), 0).UTC().Format("15:04:05"),
					formatValue(p.Value),
				)
			}
			b.WriteByte('\n')
		}
	}
	if truncated {
		fmt.Fprintf(&b, "(%d more series truncated; tighten labels or wrap with topk/bottomk to narrow)\n", total-shown)
	}
	appendWarnings(&b, res.Warnings)
	return strings.TrimRight(b.String(), "\n")
}

// resolveStep parses an explicit step argument or auto-computes one such
// that the resulting series have at most maxPoints samples.
func resolveStep(raw string, start, end time.Time, maxPoints int) (time.Duration, error) {
	if raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("step %q: %w", raw, err)
		}
		if d <= 0 {
			return 0, fmt.Errorf("step %q must be positive", raw)
		}
		return d, nil
	}
	span := end.Sub(start)
	if span <= 0 {
		return time.Second, nil
	}
	sec := max(int64(math.Ceil(span.Seconds()/float64(maxPoints))), 1)
	return time.Duration(sec) * time.Second, nil
}

// parseDiscoveryWindow is the shared time-bounds helper for label discovery.
// When a matcher is provided it falls back to a sensible recent window so
// the gateway doesn't have to scan the full retention period.
func parseDiscoveryWindow(matcher, start, end string, defaultRange time.Duration) ([]string, time.Time, time.Time, error) {
	matcher = strings.TrimSpace(matcher)
	var matchers []string
	if matcher != "" {
		matchers = []string{matcher}
	}
	var startT, endT time.Time
	var err error
	if end != "" {
		endT, err = prom.ParseTime(end, nil)
		if err != nil {
			return nil, time.Time{}, time.Time{}, fmt.Errorf("end: %w", err)
		}
	} else if matcher != "" {
		endT = time.Now()
	}
	if start != "" {
		startT, err = prom.ParseTime(start, nil)
		if err != nil {
			return nil, time.Time{}, time.Time{}, fmt.Errorf("start: %w", err)
		}
	} else if matcher != "" {
		span := defaultRange
		if span <= 0 {
			span = time.Hour
		}
		startT = endT.Add(-span)
	}
	return matchers, startT, endT, nil
}
