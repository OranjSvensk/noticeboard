package board

import "testing"

func TestScopesOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"internal/web/**", "internal/web/server.go", true},
		{"internal/web/**", "internal/board/**", false},
		{"internal/**", "internal/web/server.go", true},
		{"**", "anything/at/all.txt", true},
		{"**/*.go", "docs/readme.md", false},
		{"**/*.go", "cmd/noticeboard/main.go", true},
		{"docs/*.md", "docs/vision.md", true},
		{"docs/*.md", "docs/sub/vision.md", false},
		{"docs/*.md", "docs/*.go", false},
		{"docs/a*", "docs/b*", false},
		{"docs/a*", "docs/ab*", true},
		{"cmd/noticeboard/main.go", "cmd/noticeboard/main.go", true},
		{"cmd/noticeboard/main.go", "cmd/noticeboard/main_test.go", false},
		{"web/**", "web", true}, // ** may be empty
		{`internal\web\**`, "internal/web/x.go", true},
		{"internal/web/", "internal/web", true},
		{"a/**/z.go", "a/b/c/z.go", true},
		{"a/**/z.go", "a/b/c/y.go", false},
		{"README.md", "readme.md", false},
	}
	for _, c := range cases {
		for _, pair := range [][2]string{{c.a, c.b}, {c.b, c.a}} {
			if got := scopesOverlap([]string{pair[0]}, []string{pair[1]}); got != c.want {
				t.Errorf("%q vs %q: %v, want %v", pair[0], pair[1], got, c.want)
			}
		}
	}
	if scopesOverlap(nil, []string{"**"}) {
		t.Error("an empty scope overlapped")
	}
	if !scopesOverlap([]string{"docs/**", "web/**"}, []string{"cmd/**", "web/static/app.js"}) {
		t.Error("one overlapping pair should be enough")
	}
}
