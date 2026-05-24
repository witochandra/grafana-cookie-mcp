package grafana

import (
	"net/url"
	"testing"
)

func TestNewCookieJar_ParsesMultipleCookies(t *testing.T) {
	u, _ := url.Parse("https://grafana.example.com")
	header := "_oauth2_proxy_0=aaa; _oauth2_proxy_1=bbb; grafana_session=ccc"

	jar, err := NewCookieJar(header, u)
	if err != nil {
		t.Fatalf("NewCookieJar: %v", err)
	}

	got := map[string]string{}
	for _, c := range jar.Cookies(u) {
		got[c.Name] = c.Value
	}
	want := map[string]string{
		"_oauth2_proxy_0":  "aaa",
		"_oauth2_proxy_1":  "bbb",
		"grafana_session":  "ccc",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d cookies, want %d (got=%v)", len(got), len(want), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("cookie %q = %q, want %q", k, got[k], v)
		}
	}
}

func TestNewCookieJar_QuotedValue(t *testing.T) {
	u, _ := url.Parse("https://grafana.example.com")
	// Cookie values are sometimes wrapped in double quotes (RFC 6265). The
	// parser should strip them and store the raw value.
	jar, err := NewCookieJar(`grafana_session="abc def"`, u)
	if err != nil {
		t.Fatalf("NewCookieJar: %v", err)
	}
	cookies := jar.Cookies(u)
	if len(cookies) != 1 || cookies[0].Name != "grafana_session" || cookies[0].Value != "abc def" {
		t.Fatalf("cookies = %v", cookies)
	}
}

func TestNewCookieJar_EmptyHeaderRejected(t *testing.T) {
	u, _ := url.Parse("https://grafana.example.com")
	if _, err := NewCookieJar("   ", u); err == nil {
		t.Fatal("expected error for empty header")
	}
}

func TestNewCookieJar_NilURLRejected(t *testing.T) {
	if _, err := NewCookieJar("grafana_session=abc", nil); err == nil {
		t.Fatal("expected error for nil URL")
	}
}

func TestNewCookieJar_GarbageRejected(t *testing.T) {
	u, _ := url.Parse("https://grafana.example.com")
	// A header with no `name=value` pairs should fail one way or another:
	// either http.ParseCookie returns an error, or it returns zero cookies
	// and our "no cookies parsed" guard fires.
	if _, err := NewCookieJar("not-a-cookie-just-words", u); err == nil {
		t.Fatal("expected error for garbage input")
	}
}
