package grafana

import "strings"

// MatchGlob reports whether name matches a simple glob with `*` as the
// only wildcard. The match is case-sensitive (datasource names in Grafana
// are case-sensitive too). An empty pattern matches nothing.
//
// We deliberately don't pull in path/filepath.Match: that family treats
// `/` specially and forbids it inside `*`, neither of which is desirable
// for datasource names.
func MatchGlob(name, pattern string) bool {
	if pattern == "" {
		return false
	}
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return name == pattern
	}

	if !strings.HasPrefix(name, parts[0]) {
		return false
	}
	rest := name[len(parts[0]):]

	for i := 1; i < len(parts)-1; i++ {
		idx := strings.Index(rest, parts[i])
		if idx < 0 {
			return false
		}
		rest = rest[idx+len(parts[i]):]
	}

	return strings.HasSuffix(rest, parts[len(parts)-1])
}

// AnyGlobMatch reports whether name matches any of the given patterns.
func AnyGlobMatch(name string, patterns []string) bool {
	for _, p := range patterns {
		if MatchGlob(name, p) {
			return true
		}
	}
	return false
}
