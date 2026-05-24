# grafana-cookie-mcp

A stdio MCP server that proxies PromQL through Grafana using your browser's
`Cookie:` header — no service-account token required.

It exposes a Grafana-backed Prometheus stack to MCP clients (Cursor, Claude
Desktop, Continue, ...) over stdio, speaking the standard PromQL HTTP API via
Grafana's `/api/datasources/uid/<uid>/resources/api/v1/*` proxy and
authenticating with the same browser session cookies you already use to view
dashboards.

### Why not [`grafana/mcp-grafana`](https://github.com/grafana/mcp-grafana)?

The official server is excellent but defaults to a Grafana service-account
token and exposes the broader Grafana surface (dashboards, alerts, incidents,
OnCall, …). `grafana-cookie-mcp` is intentionally narrower:

- **Cookie-first auth.** Reuse the session you already have in your browser —
  useful when your Grafana sits behind oauth2-proxy / SSO and creating a
  service account is more friction than it's worth.
- **PromQL-scoped.** Just the seven Prometheus query tools below; nothing else
  to audit.
- **Stdio only.** Designed to be launched as a subprocess by an MCP client.

## Tools exposed

| Tool | What it does |
| --- | --- |
| `list_datasources` | List configured Prometheus datasources (name + description). Always call this first. |
| `promql_instant_query` | Evaluate a PromQL expression at a single point in time. |
| `promql_range_query` | Evaluate over a time window; returns per-series summary (n/min/max/avg/last) plus a tail of recent points. |
| `list_metric_names` | Discover available metric names, optionally filtered by a label matcher. |
| `list_label_names` | List label keys present in a datasource. |
| `list_label_values` | List the distinct values for a given label. |
| `find_series` | Enumerate the series matching one or more matchers (cardinality exploration). |

## Build

Requires Go 1.25+.

```bash
make build          # builds ./bin/grafana-cookie-mcp
```

## Configure

The server reads its configuration from environment variables (or a `.env`
file in its working directory). At minimum you need `GRAFANA_URL` and
`GRAFANA_COOKIE`.

| Var | Default | Notes |
| --- | --- | --- |
| `GRAFANA_URL` | _required_ | Grafana base URL with scheme. Sub-paths (e.g. `/graph`) are preserved. |
| `GRAFANA_COOKIE` | _required_ | Raw `Cookie:` request header copied from your browser's DevTools. Includes every cookie Grafana needs (oauth2-proxy chunks, `grafana_session`, etc.). |
| `GRAFANA_ORG_ID` | — | Optional `X-Grafana-Org-Id` header value. |
| `GRAFANA_DATASOURCE_INCLUDE` | — | Optional comma-separated globs (`*` only) that datasource names must match. |
| `GRAFANA_DATASOURCE_EXCLUDE` | — | Optional comma-separated globs to drop. |
| `PROM_TIMEOUT` | `30s` | Per-request timeout for Prometheus calls. |
| `PROM_DEFAULT_RANGE` | `1h` | Default lookback for `promql_range_query` when `start` is omitted. |

### Getting your cookie value

No browser extension required — copy the live `Cookie:` request header
straight from DevTools:

1. Open Grafana in your browser, signed in.
2. Open DevTools (`F12` or `Ctrl+Shift+I` / `Cmd+Opt+I`) and go to the
   **Network** panel.
3. Reload the page so requests appear, then click any `/api/...` row.
4. In the request's **Headers** tab, find the **`Cookie`** request header.
5. Right-click the value and **Copy value** (or select-all and copy).
6. Paste it as `GRAFANA_COOKIE` in your `.env` or `mcp.json`. Wrap in
   single quotes — cookie values commonly contain `;`, `=`, and spaces.

The pasted string contains every cookie the browser sends to Grafana, so
oauth2-proxy multi-chunk sessions (`_oauth2_proxy_0`, `_oauth2_proxy_1`,
…) are handled automatically.

oauth2-proxy sessions typically last 1–24h. When the agent reports
`grafana session invalid`, re-copy the header and restart the server.

## Wire into Cursor

Drop into `~/.cursor/mcp.json` (or your workspace's `.cursor/mcp.json`):

```json
{
  "mcpServers": {
    "grafana": {
      "command": "/absolute/path/to/grafana-cookie-mcp/bin/grafana-cookie-mcp",
      "env": {
        "GRAFANA_URL": "https://grafana.example.com",
        "GRAFANA_COOKIE": "_oauth2_proxy_0=...; _oauth2_proxy_1=...; grafana_session=...",
        "GRAFANA_ORG_ID": "1"
      }
    }
  }
}
```

Restart Cursor (or reload the MCP server from the UI). Once Cursor finishes
the handshake the seven tools above are available to the chat agent — start a
new chat and ask something like:

> List the Grafana datasources, then query CPU usage on team-orders.

Cursor will call `list_datasources`, pick the right one, then chain
`promql_*` calls.

## Wire into Claude Desktop / Continue

Same idea — point the client at the binary path with the same env vars.
Both speak MCP-stdio.

## Logging

All logs go to **stderr**; stdout is reserved for the JSON-RPC transport.
When debugging from a terminal, run the binary directly with the env set and
watch stderr.

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| `grafana session invalid (http 302)` at startup | Cookies expired. Re-copy the `Cookie:` header from DevTools (see [Getting your cookie value](#getting-your-cookie-value)) and restart the MCP server. |
| `GRAFANA_COOKIE is not set` | Set the env var or define it in `.env` / `mcp.json`. |
| `grafana: parse cookie header` | The value is malformed — make sure you pasted the full header value (single line, `name=value` pairs separated by `; `). |
| `no Prometheus datasources matched after filtering` | Your `GRAFANA_DATASOURCE_INCLUDE` / `_EXCLUDE` globs filtered everything out, or no datasources of type `prometheus` exist. Loosen the filters. |
| `unknown datasource "<name>" (available: ...)` from the model | Always start with `list_datasources` so the model uses an exact name. |

## Tests

```bash
make test
```

All tests are offline — `httptest` fakes stand in for both Grafana and the
per-datasource Prometheus proxy.

## License

[MIT](LICENSE) © 2026 Wito Chandra
