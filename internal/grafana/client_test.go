package grafana

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func newTestClient(t *testing.T, orgID string, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(srv.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: "_oauth2_proxy", Value: "test"}})

	hc := NewHTTPClient(jar, time.Second)
	c, err := NewClient(u, orgID, hc)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c, srv
}

func TestNewClient_Validation(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	hc := NewHTTPClient(jar, time.Second)
	okURL, _ := url.Parse("https://grafana.example.com")
	cases := []struct {
		name string
		url  *url.URL
		hc   *http.Client
	}{
		{"nil url", nil, hc},
		{"nil http client", okURL, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewClient(tc.url, "", tc.hc); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestClient_WhoAmI_Happy(t *testing.T) {
	var gotOrg string
	c, _ := newTestClient(t, "1", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/user" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotOrg = r.Header.Get("X-Grafana-Org-Id")
		fmt.Fprint(w, `{"id":7,"login":"alice","email":"alice@example.com","orgId":1}`)
	})

	u, err := c.WhoAmI(context.Background())
	if err != nil {
		t.Fatalf("WhoAmI: %v", err)
	}
	if u.ID != 7 || u.Email != "alice@example.com" {
		t.Errorf("user = %+v", u)
	}
	if gotOrg != "1" {
		t.Errorf("X-Grafana-Org-Id = %q", gotOrg)
	}
}

func TestClient_WhoAmI_RedirectToIdP(t *testing.T) {
	c, _ := newTestClient(t, "", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "https://accounts.google.com/o/oauth2/auth?client_id=...")
		w.WriteHeader(http.StatusFound)
	})

	_, err := c.WhoAmI(context.Background())
	if err == nil {
		t.Fatal("want error")
	}
	var ies *ErrInvalidSession
	if !errors.As(err, &ies) {
		t.Fatalf("err type = %T (%v)", err, err)
	}
	if ies.StatusCode != http.StatusFound {
		t.Errorf("status = %d", ies.StatusCode)
	}
}

func TestClient_WhoAmI_HTMLLoginPage(t *testing.T) {
	c, _ := newTestClient(t, "", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "<!doctype html><html><body>login</body></html>")
	})
	_, err := c.WhoAmI(context.Background())
	var ies *ErrInvalidSession
	if !errors.As(err, &ies) {
		t.Fatalf("err = %v (%T)", err, err)
	}
}

func TestClient_ListDatasources(t *testing.T) {
	c, _ := newTestClient(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/datasources" {
			t.Errorf("path = %q", r.URL.Path)
		}
		fmt.Fprint(w, `[{"uid":"a","name":"prom-prod","type":"prometheus"},
		                {"uid":"b","name":"loki-prod","type":"loki"}]`)
	})
	got, err := c.ListDatasources(context.Background())
	if err != nil {
		t.Fatalf("ListDatasources: %v", err)
	}
	if len(got) != 2 || got[0].Name != "prom-prod" || got[1].Type != "loki" {
		t.Errorf("ds = %+v", got)
	}
}

func TestClient_ProxyBaseURL(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	hc := NewHTTPClient(jar, time.Second)
	u, _ := url.Parse("https://grafana.example.com/graph/")
	c, err := NewClient(u, "", hc)
	if err != nil {
		t.Fatal(err)
	}
	got := c.ProxyBaseURL("abc123")
	want := "https://grafana.example.com/graph/api/datasources/uid/abc123/resources/api/v1"
	if got != want {
		t.Errorf("ProxyBaseURL = %s, want %s", got, want)
	}
}

func TestClient_Headers_OmitsOrgIDWhenEmpty(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	hc := NewHTTPClient(jar, time.Second)
	u, _ := url.Parse("https://grafana.example.com")
	c, _ := NewClient(u, "", hc)
	if got := c.Headers(); len(got) != 0 {
		t.Errorf("Headers = %v, want empty", got)
	}
}
