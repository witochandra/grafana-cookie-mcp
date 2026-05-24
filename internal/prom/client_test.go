package prom

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestPromClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := NewClient(ClientOptions{
		Name:    "test",
		BaseURL: srv.URL,
		Timeout: time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c, srv
}

func TestClient_InstantQuery(t *testing.T) {
	c, _ := newTestPromClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/query" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("query"); got != `up{job="x"}` {
			t.Errorf("query = %q", got)
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[
			{"metric":{"__name__":"up","job":"x","instance":"a"},"value":[1748080800,"1"]},
			{"metric":{"__name__":"up","job":"x","instance":"b"},"value":[1748080800,"0"]}
		]}}`)
	})

	res, err := c.InstantQuery(context.Background(), `up{job="x"}`, time.Time{})
	if err != nil {
		t.Fatalf("InstantQuery: %v", err)
	}
	if res.Type != ResultVector || len(res.Vector) != 2 {
		t.Fatalf("res = %+v", res)
	}
	if res.Vector[0].Value.Value != 1 {
		t.Errorf("first value = %v", res.Vector[0].Value.Value)
	}
}

func TestClient_RangeQuery(t *testing.T) {
	c, _ := newTestPromClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/query_range" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("step"); got != "60s" {
			t.Errorf("step = %q", got)
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"__name__":"x"},"values":[[1,"1"],[2,"2"],[3,"3"]]}
		]}}`)
	})

	start := time.Unix(1, 0)
	end := time.Unix(3, 0)
	res, err := c.RangeQuery(context.Background(), "x", start, end, time.Minute)
	if err != nil {
		t.Fatalf("RangeQuery: %v", err)
	}
	if res.Type != ResultMatrix || len(res.Matrix) != 1 || len(res.Matrix[0].Samples) != 3 {
		t.Fatalf("res = %+v", res)
	}
}

func TestClient_LabelValues(t *testing.T) {
	c, _ := newTestPromClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/label/job/values" {
			t.Errorf("path = %q", r.URL.Path)
		}
		fmt.Fprint(w, `{"status":"success","data":["a","b","c"]}`)
	})

	got, err := c.LabelValues(context.Background(), "job", nil, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("LabelValues: %v", err)
	}
	if len(got) != 3 || got[0] != "a" {
		t.Errorf("values = %v", got)
	}
}

func TestClient_Series(t *testing.T) {
	c, _ := newTestPromClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/series" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("match[]"); got != `{job="x"}` {
			t.Errorf("match[] = %q", got)
		}
		fmt.Fprint(w, `{"status":"success","data":[
			{"__name__":"up","job":"x","instance":"a"},
			{"__name__":"up","job":"x","instance":"b"}
		]}`)
	})

	rows, err := c.Series(context.Background(), []string{`{job="x"}`}, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("Series: %v", err)
	}
	if len(rows) != 2 || rows[0]["instance"] != "a" {
		t.Errorf("rows = %v", rows)
	}
}

func TestClient_APIError(t *testing.T) {
	c, _ := newTestPromClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"status":"error","errorType":"bad_data","error":"parse error"}`)
	})
	_, err := c.InstantQuery(context.Background(), "garbage", time.Time{})
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("err = %v (%T)", err, err)
	}
	if ae.StatusCode != http.StatusBadRequest || ae.ErrorType != "bad_data" {
		t.Errorf("APIError = %+v", ae)
	}
}

func TestRangeQuery_RequiresValidWindow(t *testing.T) {
	c, _ := newTestPromClient(t, func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("server must not be hit")
	})
	if _, err := c.RangeQuery(context.Background(), "x", time.Time{}, time.Time{}, time.Minute); err == nil {
		t.Fatal("expected error")
	}
	if _, err := c.RangeQuery(context.Background(), "x", time.Unix(2, 0), time.Unix(1, 0), time.Minute); err == nil {
		t.Fatal("expected error for end<start")
	}
}
