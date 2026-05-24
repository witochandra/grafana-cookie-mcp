package prom

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ParseTime accepts a small grammar friendly to LLM-generated arguments:
//
//   - "" / "now"           → time.Now()
//   - "now-15m" / "now+1h" → relative offset using Go's time.ParseDuration
//   - "<unix-seconds>"     → integer or fractional seconds since the epoch
//   - RFC3339[Nano]        → absolute timestamp
//
// The "now" reference uses the provided clock so tests can pin the value.
// Pass nil to use time.Now.
func ParseTime(s string, now func() time.Time) (time.Time, error) {
	if now == nil {
		now = time.Now
	}
	s = strings.TrimSpace(s)
	if s == "" || s == "now" {
		return now(), nil
	}

	if rest, ok := strings.CutPrefix(s, "now-"); ok {
		d, err := time.ParseDuration(rest)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse relative time %q: %w", s, err)
		}
		return now().Add(-d), nil
	}
	if rest, ok := strings.CutPrefix(s, "now+"); ok {
		d, err := time.ParseDuration(rest)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse relative time %q: %w", s, err)
		}
		return now().Add(d), nil
	}

	if t, ok := parseUnixSecondsString(s); ok {
		return t, nil
	}

	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}

	return time.Time{}, fmt.Errorf("parse time %q: unrecognized format (expected RFC3339, unix seconds, or now[-+]<duration>)", s)
}

// FormatPromTime renders t the way Prometheus' HTTP API expects: Unix
// seconds with millisecond precision.
func FormatPromTime(t time.Time) string {
	return strconv.FormatFloat(float64(t.UnixNano())/1e9, 'f', 3, 64)
}

func parseUnixSecondsString(s string) (time.Time, bool) {
	sign := int64(1)
	rest := s
	if strings.HasPrefix(rest, "-") {
		sign = -1
		rest = rest[1:]
	} else if strings.HasPrefix(rest, "+") {
		rest = rest[1:]
	}
	if rest == "" {
		return time.Time{}, false
	}

	secPart, fracPart, hasFrac := strings.Cut(rest, ".")
	if secPart == "" && !hasFrac {
		return time.Time{}, false
	}
	if secPart == "" {
		secPart = "0"
	}
	sec, err := strconv.ParseInt(secPart, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	var nsec int64
	if hasFrac {
		if fracPart == "" || len(fracPart) > 9 {
			return time.Time{}, false
		}
		padded := fracPart + strings.Repeat("0", 9-len(fracPart))
		n, err := strconv.ParseInt(padded, 10, 64)
		if err != nil {
			return time.Time{}, false
		}
		nsec = n
	}
	return time.Unix(sign*sec, sign*nsec).UTC(), true
}
