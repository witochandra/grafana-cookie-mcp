package prom

import (
	"strings"
	"testing"
	"time"
)

func TestParseTime(t *testing.T) {
	now := time.Date(2026, 5, 24, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	cases := []struct {
		in   string
		want time.Time
		err  bool
	}{
		{"", now, false},
		{"now", now, false},
		{"now-15m", now.Add(-15 * time.Minute), false},
		{"now+1h", now.Add(time.Hour), false},
		{"1748080800", time.Unix(1748080800, 0).UTC(), false},
		{"1748080800.5", time.Unix(1748080800, 500000000).UTC(), false},
		{"2026-05-24T10:00:00Z", time.Date(2026, 5, 24, 10, 0, 0, 0, time.UTC), false},
		{"garbage", time.Time{}, true},
		{"now-foo", time.Time{}, true},
	}
	for _, tc := range cases {
		got, err := ParseTime(tc.in, clock)
		if (err != nil) != tc.err {
			t.Errorf("ParseTime(%q) err = %v, wantErr %v", tc.in, err, tc.err)
			continue
		}
		if !tc.err && !got.Equal(tc.want) {
			t.Errorf("ParseTime(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestFormatPromTime(t *testing.T) {
	got := FormatPromTime(time.Unix(1748080800, 500000000))
	if !strings.HasPrefix(got, "1748080800") {
		t.Errorf("FormatPromTime = %s", got)
	}
}
