package board

import (
	"path"
	"strings"
)

// scopesOverlap reports whether two scopes could touch the same file: some
// pattern in a and some pattern in b match at least one common path. A
// bounty with no scope overlaps nothing.
func scopesOverlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if patternsOverlap(splitPattern(x), splitPattern(y)) {
				return true
			}
		}
	}
	return false
}

func splitPattern(p string) []string {
	p = strings.Trim(strings.ReplaceAll(p, `\`, "/"), "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// patternsOverlap compares two slash-separated glob patterns segment by
// segment. "**" matches any number of segments (including none); "*", "?"
// and [...] work within one segment, as in path.Match. When unsure, it
// says they overlap: a needless warning is better than a missed one.
func patternsOverlap(a, b []string) bool {
	switch {
	case len(a) == 0 && len(b) == 0:
		return true
	case len(a) > 0 && a[0] == "**":
		// ** takes no segments, or one more of b's.
		return patternsOverlap(a[1:], b) || (len(b) > 0 && patternsOverlap(a, b[1:]))
	case len(b) > 0 && b[0] == "**":
		return patternsOverlap(b, a)
	case len(a) == 0 || len(b) == 0:
		return false
	}
	return segmentsOverlap(a[0], b[0]) && patternsOverlap(a[1:], b[1:])
}

func hasMeta(s string) bool { return strings.ContainsAny(s, "*?[") }

// segmentsOverlap reports whether two single-segment patterns could match
// the same name.
func segmentsOverlap(x, y string) bool {
	switch {
	case !hasMeta(x) && !hasMeta(y):
		return x == y
	case !hasMeta(y):
		ok, err := path.Match(x, y)
		return ok || err != nil
	case !hasMeta(x):
		ok, err := path.Match(y, x)
		return ok || err != nil
	}
	// Both have wildcards. They can't overlap if their fixed starts or
	// fixed ends disagree, as in "a*" and "b*", or "*.go" and "*.md".
	px, py := fixedPrefix(x), fixedPrefix(y)
	if !strings.HasPrefix(px, py) && !strings.HasPrefix(py, px) {
		return false
	}
	sx, sy := fixedSuffix(x), fixedSuffix(y)
	return strings.HasSuffix(sx, sy) || strings.HasSuffix(sy, sx)
}

func fixedPrefix(s string) string {
	if i := strings.IndexAny(s, "*?["); i >= 0 {
		return s[:i]
	}
	return s
}

func fixedSuffix(s string) string {
	if i := strings.LastIndexAny(s, "*?]"); i >= 0 {
		return s[i+1:]
	}
	return s
}
