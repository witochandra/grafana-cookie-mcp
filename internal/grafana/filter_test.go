package grafana

import "testing"

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pattern string
		name    string
		want    bool
	}{
		{"", "anything", false},
		{"prom-prod", "prom-prod", true},
		{"prom-prod", "prom-staging", false},
		{"prod-*", "prod-orders", true},
		{"prod-*", "staging-orders", false},
		{"*-canary", "prod-canary", true},
		{"*-canary", "prod-prod", false},
		{"prom-*-orders", "prom-prod-orders", true},
		{"prom-*-orders", "prom-payments", false},
	}
	for _, tc := range cases {
		if got := MatchGlob(tc.name, tc.pattern); got != tc.want {
			t.Errorf("MatchGlob(%q, %q) = %v, want %v", tc.name, tc.pattern, got, tc.want)
		}
	}
}

func TestAnyGlobMatch(t *testing.T) {
	if !AnyGlobMatch("prod-orders", []string{"staging-*", "prod-*"}) {
		t.Error("expected match")
	}
	if AnyGlobMatch("dev-orders", []string{"staging-*", "prod-*"}) {
		t.Error("expected no match")
	}
	if AnyGlobMatch("prod-orders", nil) {
		t.Error("nil patterns should not match")
	}
}
