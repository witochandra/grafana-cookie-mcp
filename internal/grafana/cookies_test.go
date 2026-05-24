package grafana

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCookieJar_FiltersByHost(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "cookies.txt")
	body := "" +
		"# Netscape HTTP Cookie File\n" +
		"grafana.example.com\tFALSE\t/\tFALSE\t0\tsessionid\tabc123\n" +
		"#HttpOnly_grafana.example.com\tFALSE\t/\tTRUE\t0\t_oauth2_proxy\txyz\n" +
		"accounts.google.com\tFALSE\t/\tTRUE\t0\tHSID\tdrop\n" +
		"\n" + // blank line
		"# comment line\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	u, _ := url.Parse("https://grafana.example.com")
	jar, err := LoadCookieJar(p, u)
	if err != nil {
		t.Fatalf("LoadCookieJar: %v", err)
	}
	cookies := jar.Cookies(u)
	if len(cookies) != 2 {
		t.Fatalf("want 2 cookies, got %d (%v)", len(cookies), cookies)
	}
	got := map[string]string{}
	for _, c := range cookies {
		got[c.Name] = c.Value
	}
	if got["sessionid"] != "abc123" || got["_oauth2_proxy"] != "xyz" {
		t.Errorf("cookies = %v", got)
	}
	if _, ok := got["HSID"]; ok {
		t.Error("Google cookie leaked into Grafana jar")
	}
}

func TestLoadCookieJar_NoMatchingCookies(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "cookies.txt")
	if err := os.WriteFile(p, []byte("accounts.google.com\tFALSE\t/\tTRUE\t0\tHSID\tx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://grafana.example.com")
	if _, err := LoadCookieJar(p, u); err == nil {
		t.Fatal("expected error when no cookies match host")
	}
}

func TestLoadCookieJar_FileMissing(t *testing.T) {
	u, _ := url.Parse("https://grafana.example.com")
	if _, err := LoadCookieJar("/no/such/file", u); err == nil {
		t.Fatal("expected error")
	}
}
