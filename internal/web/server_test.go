package web_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/OranjSvensk/noticeboard/internal/board"
	"github.com/OranjSvensk/noticeboard/internal/web"
)

var (
	ctx    = context.Background()
	person = board.PersonActor()
	wren   = board.AgentActor("wren")
)

func newUI(t *testing.T) (*board.Board, *httptest.Server) {
	t.Helper()
	b, err := board.Open(ctx, filepath.Join(t.TempDir(), "board.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	done := make(chan struct{})
	h, err := web.NewHandler(b, web.Options{Done: done, Heartbeat: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	// Cleanups run last first: end the live streams, then stop the server.
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(done) })
	return b, srv
}

var client = &http.Client{
	Timeout:       5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func get(t *testing.T, url string, host ...string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if len(host) > 0 {
		req.Host = host[0]
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(body)
}

func seed(t *testing.T, b *board.Board) {
	t.Helper()
	if _, err := b.CreateProject(ctx, person, board.Project{Key: "NB", Name: "noticeboard"}); err != nil {
		t.Fatal(err)
	}
	for _, nb := range []board.NewBounty{
		{Title: "Write the docs", Labels: []string{"docs"}},
		{Title: "Fix <script>alert(1)</script> bug", Priority: board.PriorityHigh, Labels: []string{"ui"}},
	} {
		nb.Project = "NB"
		if _, err := b.Create(ctx, person, nb); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Create(ctx, wren, board.NewBounty{Project: "NB", Title: "Wren's idea"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Claim(ctx, wren, "NB-1"); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyBoardExplainsSetup(t *testing.T) {
	_, srv := newUI(t)
	code, _, body := get(t, srv.URL+"/")
	if code != 200 || !strings.Contains(body, "noticeboard project add") {
		t.Fatalf("got %d: %s", code, body)
	}
}

func TestHomeListsProjects(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	if _, err := b.CreateProject(ctx, person, board.Project{Key: "EZ", Name: "Second <b>board</b>"}); err != nil {
		t.Fatal(err)
	}
	code, _, body := get(t, srv.URL+"/")
	if code != http.StatusOK {
		t.Fatalf("got %d", code)
	}
	for _, want := range []string{
		`<a href="/p/NB">NB</a>`, `<a href="/p/EZ">EZ</a>`,
		"Second &lt;b&gt;board&lt;/b&gt;", // names are escaped
		`id="addproject"`, `href="/tokens"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home page lacks %q", want)
		}
	}
	// The live fragment has NB's counts: one proposed, one open, one
	// claimed, three in all.
	_, _, frag := get(t, srv.URL+"/overview")
	row := frag[strings.Index(frag, `href="/p/NB"`):]
	row = row[:strings.Index(row, "</tr>")]
	cells := regexp.MustCompile(`<td[^>]*>(\d+)</td>`).FindAllStringSubmatch(row, -1)
	var got []string
	for _, c := range cells {
		got = append(got, c[1])
	}
	if want := "1 1 1 0 0 0 0 0 3"; strings.Join(got, " ") != want {
		t.Fatalf("NB counts = %v, want %s", got, want)
	}
}

func TestBoardPage(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	code, h, body := get(t, srv.URL+"/p/NB")
	if code != 200 {
		t.Fatalf("got %d", code)
	}
	if !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Fatalf("content type %q", h.Get("Content-Type"))
	}
	for _, want := range []string{
		"Proposed", "Open", "Claimed", "In progress", "Needs review", "Done",
		"Write the docs", "Wren&#39;s idea", `id="card-NB-1"`, "wren", "min left",
		`<option>docs</option>`, `<option>wren</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	// Titles are escaped, never run.
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatal("bounty title rendered as HTML")
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatal("escaped title missing")
	}
}

func TestFilters(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	cases := map[string][]string{
		"?label=ui":                 {"NB-2"},
		"?priority=high":            {"NB-2"},
		"?agent=wren":               {"NB-1", "NB-3"}, // holds one, proposed the other
		"?label=docs&priority=high": nil,
	}
	for q, want := range cases {
		_, _, body := get(t, srv.URL+"/p/NB/board"+q)
		for _, id := range []string{"NB-1", "NB-2", "NB-3"} {
			shown := strings.Contains(body, `id="card-`+id+`"`)
			wanted := false
			for _, w := range want {
				wanted = wanted || w == id
			}
			if shown != wanted {
				t.Errorf("%s: %s shown=%v, want %v", q, id, shown, wanted)
			}
		}
	}
}

func TestDetail(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	if _, err := b.AddNote(ctx, wren, "NB-1", "progress <b>bold</b>"); err != nil {
		t.Fatal(err)
	}
	code, _, body := get(t, srv.URL+"/b/NB-1")
	if code != 200 || !strings.Contains(body, "Write the docs") || !strings.Contains(body, "Claimed by wren.") {
		t.Fatalf("got %d: %s", code, body)
	}
	if strings.Contains(body, "<b>bold</b>") || !strings.Contains(body, "&lt;b&gt;bold&lt;/b&gt;") {
		t.Fatal("note not escaped")
	}
	if code, _, _ := get(t, srv.URL+"/b/NB-99"); code != 404 {
		t.Fatalf("missing bounty: %d", code)
	}
	if code, _, _ := get(t, srv.URL+"/p/ZZ"); code != 404 {
		t.Fatalf("missing project: %d", code)
	}
}

func TestNonLoopbackHostRefused(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	for _, host := range []string{"evil.example", "evil.example:8766", "192.168.1.5:8766", "host.docker.internal:8766"} {
		if code, _, _ := get(t, srv.URL+"/p/NB", host); code != http.StatusForbidden {
			t.Errorf("Host %s: got %d, want 403", host, code)
		}
	}
	for _, host := range []string{"localhost:8766", "127.0.0.1:8766", "[::1]:8766", "localhost"} {
		if code, _, _ := get(t, srv.URL+"/p/NB", host); code != 200 {
			t.Errorf("Host %s: got %d, want 200", host, code)
		}
	}
}

func TestSecurityHeadersAndMethods(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	_, h, _ := get(t, srv.URL+"/p/NB")
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"script-src 'self'", "frame-ancestors 'none'", "default-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	if strings.Contains(csp, "unsafe") {
		t.Errorf("CSP allows unsafe sources: %q", csp)
	}
	if h.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("nosniff missing")
	}
	// Without the CSRF value, nothing but GET gets past the guard, whatever
	// the path.
	for _, m := range []string{"POST", "PUT", "DELETE"} {
		for _, p := range []string{"/p/NB", "/b/NB-1/act", "/p/NB/bounties"} {
			req, _ := http.NewRequest(m, srv.URL+p, nil)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s: got %d, want 403", m, p, resp.StatusCode)
			}
		}
	}
}

func TestStaticFiles(t *testing.T) {
	_, srv := newUI(t)
	for path, typ := range map[string]string{
		"/static/htmx.min.js": "javascript",
		"/static/app.js":      "javascript",
		"/static/style.css":   "text/css",
	} {
		code, h, body := get(t, srv.URL+path)
		if code != 200 || !strings.Contains(h.Get("Content-Type"), typ) || len(body) < 100 {
			t.Errorf("%s: %d %q (%d bytes)", path, code, h.Get("Content-Type"), len(body))
		}
	}
	if code, _, _ := get(t, srv.URL+"/static/../web.go"); code == 200 {
		t.Error("path escaped static/")
	}
}

// A change on the board reaches an open live-update stream as a "change"
// event.
func TestLiveUpdates(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	req, _ := http.NewRequest("GET", srv.URL+"/events", nil)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}

	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitFor := func(want string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatalf("stream ended before %q", want)
				}
				if l == want {
					return
				}
			case <-deadline:
				t.Fatalf("no %q within 3s", want)
			}
		}
	}
	waitFor(": ping") // the stream is open and idle

	if _, err := b.AddNote(ctx, wren, "NB-1", "a change"); err != nil {
		t.Fatal(err)
	}
	waitFor("event: change")
}

func TestOverlapDot(t *testing.T) {
	b, srv := newUI(t)
	if _, err := b.CreateProject(ctx, person, board.Project{Key: "NB", MaxActive: -1}); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"web/**", "web/static/app.js", "docs/**"} {
		if _, err := b.Create(ctx, person, board.NewBounty{Project: "NB", Title: scope, Scope: []string{scope}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"NB-1", "NB-2", "NB-3"} {
		if _, err := b.Claim(ctx, board.AgentActor("a"+id), id); err != nil {
			t.Fatal(err)
		}
	}
	_, _, body := get(t, srv.URL+"/p/NB/board")
	if strings.Count(body, `class="overlap"`) != 2 || !strings.Contains(body, "Scope overlaps NB-2") {
		t.Fatalf("want dots on NB-1 and NB-2 only: %s", body)
	}
	_, _, body = get(t, srv.URL+"/b/NB-1")
	if !strings.Contains(body, "Overlaps") || !strings.Contains(body, `hx-get="/b/NB-2"`) {
		t.Fatal("detail lacks the overlap line")
	}
}
