// Command grafana-cookie-mcp is an MCP (Model Context Protocol) server that
// exposes Prometheus query tools backed by a Grafana session cookie.
// It speaks the JSON-RPC MCP protocol over stdin/stdout (stdio
// transport) so MCP clients like Cursor can launch it as a subprocess
// and use the tools it provides directly from chat.
//
// Tools registered:
//
//	list_datasources
//	promql_instant_query
//	promql_range_query
//	list_metric_names
//	list_label_names
//	list_label_values
//	find_series
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/joho/godotenv"
	"github.com/mark3labs/mcp-go/server"

	"github.com/witochandra/grafana-cookie-mcp/internal/config"
	"github.com/witochandra/grafana-cookie-mcp/internal/grafana"
	"github.com/witochandra/grafana-cookie-mcp/internal/mcptools"
	"github.com/witochandra/grafana-cookie-mcp/internal/prom"
)

// version is stamped onto the MCP handshake so clients can show what
// they're talking to. Bump on user-visible changes.
const version = "0.1.0"

func main() {
	// All logs go to stderr — stdout is the MCP transport.
	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ltime)

	if err := run(); err != nil {
		log.Printf("fatal: %s", err)
		os.Exit(1)
	}
}

func run() error {
	// .env is best-effort: when launched by Cursor the env block in
	// mcp.json supplies everything, and there's no .env on disk.
	_ = godotenv.Load()

	cfg, err := config.Load()
	if err != nil {
		switch {
		case errors.Is(err, config.ErrMissingGrafanaURL):
			return fmt.Errorf("%w\nSet GRAFANA_URL to your Grafana base URL (see .env.example)", err)
		case errors.Is(err, config.ErrMissingCookiesFile):
			return fmt.Errorf("%w\nExport cookies.txt from your browser (see README.md) and set GRAFANA_COOKIES_FILE", err)
		}
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	jar, err := grafana.LoadCookieJar(cfg.CookiesFile, cfg.URL)
	if err != nil {
		return err
	}
	hc := grafana.NewHTTPClient(jar, cfg.Timeout)
	gc, err := grafana.NewClient(cfg.URL, cfg.OrgID, hc)
	if err != nil {
		return err
	}

	// Validate the session up front so a stale cookie surfaces as a
	// clean message at startup rather than as a confusing failure on
	// the first MCP tool call.
	if _, err := gc.WhoAmI(ctx); err != nil {
		var ies *grafana.ErrInvalidSession
		if errors.As(err, &ies) {
			return fmt.Errorf(
				"grafana auth failed: %w\nrefresh %s from your browser (see README.md)",
				err, cfg.CookiesFile,
			)
		}
		return fmt.Errorf("grafana auth: %w", err)
	}

	registry, err := prom.NewRegistryFromGrafana(ctx, gc, cfg.Timeout, cfg.DsInclude, cfg.DsExclude)
	if err != nil {
		return err
	}

	log.Printf("grafana-cookie-mcp %s ready  grafana=%s  datasources=%d", version, cfg.URL.Host, registry.Len())

	srv := server.NewMCPServer(
		"grafana-cookie-mcp",
		version,
		server.WithToolCapabilities(true),
		server.WithRecovery(),
	)
	mcptools.Register(srv, registry, cfg.DefaultRange)

	if err := server.ServeStdio(srv); err != nil {
		return fmt.Errorf("serve stdio: %w", err)
	}
	return nil
}
