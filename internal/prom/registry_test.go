package prom

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/witochandra/ai-agent/grafana-mcp/internal/grafana"
)

// fakeGrafana stands in for a real Grafana: it returns a fixed datasource
// list at /api/datasources and proxies /api/datasources/uid/<uid>/resources/api/v1/*
// calls into a no-op success envelope. The MCP tools never hit it directly
// — the registry-built clients do.
func fakeGrafana(t *testing.T, datasources string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/datasources":
			fmt.Fprint(w, datasources)
		case strings.Contains(r.URL.Path, "/resources/api/v1/labels"):
			fmt.Fprint(w, `{"status":"success","data":["job","instance"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newGrafanaClient(t *testing.T, srv *httptest.Server) *grafana.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(srv.URL)
	hc := grafana.NewHTTPClient(jar, time.Second)
	c, err := grafana.NewClient(u, "", hc)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewRegistryFromGrafana_FiltersTypeAndGlob(t *testing.T) {
	srv := fakeGrafana(t, `[
		{"uid":"a","name":"prom-prod","type":"prometheus"},
		{"uid":"b","name":"prom-canary","type":"prometheus"},
		{"uid":"c","name":"loki-prod","type":"loki"},
		{"uid":"d","name":"prom-aws","type":"grafana-amazonprometheus-datasource"}
	]`)
	gc := newGrafanaClient(t, srv)

	reg, err := NewRegistryFromGrafana(context.Background(), gc, time.Second,
		[]string{"prom-*"}, []string{"*-canary"})
	if err != nil {
		t.Fatalf("NewRegistryFromGrafana: %v", err)
	}
	got := reg.Names()
	want := []string{"prom-aws", "prom-prod"}
	if len(got) != len(want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names = %v, want %v", got, want)
		}
	}
}

func TestNewRegistryFromGrafana_NoMatches(t *testing.T) {
	srv := fakeGrafana(t, `[{"uid":"c","name":"loki","type":"loki"}]`)
	gc := newGrafanaClient(t, srv)
	if _, err := NewRegistryFromGrafana(context.Background(), gc, time.Second, nil, nil); err == nil {
		t.Fatal("expected error when no Prometheus datasources match")
	}
}

func TestRegistry_Get_UnknownDatasource(t *testing.T) {
	srv := fakeGrafana(t, `[{"uid":"a","name":"prom-prod","type":"prometheus"}]`)
	gc := newGrafanaClient(t, srv)
	reg, err := NewRegistryFromGrafana(context.Background(), gc, time.Second, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = reg.Get("nope")
	var ude *ErrUnknownDatasource
	if !errors.As(err, &ude) {
		t.Fatalf("err = %v (%T)", err, err)
	}
	if len(ude.Available) == 0 {
		t.Error("Available should be populated")
	}
}

func TestRegistry_ProxiesThroughGrafana(t *testing.T) {
	srv := fakeGrafana(t, `[{"uid":"a","name":"prom-prod","type":"prometheus"}]`)
	gc := newGrafanaClient(t, srv)
	reg, err := NewRegistryFromGrafana(context.Background(), gc, time.Second, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := reg.Get("prom-prod")
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.LabelNames(context.Background(), nil, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("LabelNames: %v", err)
	}
	if len(got) != 2 || got[0] != "job" {
		t.Errorf("labels = %v", got)
	}
}
