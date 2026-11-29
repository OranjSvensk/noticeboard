package web_test

import (
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

// homeCSRF reads the CSRF value from the home page, which exists even on
// an empty board.
func homeCSRF(t *testing.T, base string) string {
	t.Helper()
	_, _, body := get(t, base+"/")
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no CSRF value on the home page")
	}
	return m[1]
}

// postH is post, also returning the response headers.
func postH(t *testing.T, target, csrf string, form url.Values) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-CSRF-Token", csrf)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(body)
}

func projectNamed(t *testing.T, b *board.Board, key string) (board.Project, bool) {
	t.Helper()
	ps, err := b.ListProjects(ctx, person)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.Key == key {
			return p, true
		}
	}
	return board.Project{}, false
}

func TestAddProject(t *testing.T) {
	b, srv := newUI(t)
	csrf := homeCSRF(t, srv.URL)
	dir := t.TempDir()

	code, h, _ := postH(t, srv.URL+"/projects", csrf, url.Values{
		"key": {"web"}, "name": {"Web"}, "folder": {dir},
		"lease_minutes": {"45"}, "max_active": {"-1"}, "refuse_overlap": {"on"},
	})
	if code != http.StatusNoContent || h.Get("HX-Redirect") != "/p/WEB" {
		t.Fatalf("got %d, HX-Redirect %q", code, h.Get("HX-Redirect"))
	}
	got, _ := projectNamed(t, b, "WEB")
	want := board.Project{Key: "WEB", Name: "Web", LeaseMinutes: 45, MaxActive: -1, RefuseOverlap: true, Folder: dir}
	if got != want {
		t.Fatalf("stored %+v, want %+v", got, want)
	}

	bad := map[string]url.Values{
		"already exists":  {"key": {"WEB"}},
		"bad key":         {"key": {"9X"}},
		"relative folder": {"key": {"REL"}, "folder": {"some-dir"}},
		"missing folder":  {"key": {"MIS"}, "folder": {filepath.Join(dir, "nope")}},
		"bad number":      {"key": {"NUM"}, "lease_minutes": {"ten"}},
		"lease too long":  {"key": {"LNG"}, "lease_minutes": {"20000"}},
	}
	for name, form := range bad {
		form.Set("name", "kept <i>as typed</i>")
		code, h, body := postH(t, srv.URL+"/projects", csrf, form)
		if code != http.StatusOK || h.Get("HX-Redirect") != "" || !strings.Contains(body, `class="error"`) {
			t.Errorf("%s: got %d, redirect %q: %s", name, code, h.Get("HX-Redirect"), body)
		}
		if !strings.Contains(body, "kept &lt;i&gt;as typed&lt;/i&gt;") {
			t.Errorf("%s: the form lost what was typed", name)
		}
	}
	if ps, _ := b.ListProjects(ctx, person); len(ps) != 1 {
		t.Fatalf("%d projects after bad forms, want 1", len(ps))
	}
}

func TestProjectSettingsForm(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	csrf := csrfToken(t, srv.URL)

	code, _, body := get(t, srv.URL+"/p/NB/settings")
	if code != 200 || !strings.Contains(body, `name="lease_minutes" type="number" min="1" max="10080" value="30"`) {
		t.Fatalf("settings form: %d %s", code, body)
	}
	if code, _, _ := get(t, srv.URL+"/p/ZZ/settings"); code != http.StatusNotFound {
		t.Fatalf("unknown project: %d", code)
	}

	dir := t.TempDir()
	form := url.Values{"name": {"Board"}, "lease_minutes": {"90"}, "max_active": {"2"}, "refuse_overlap": {"on"}, "folder": {dir}}
	code, _, body = postH(t, srv.URL+"/p/NB/settings", csrf, form)
	if code != 200 || !strings.Contains(body, "Saved.") {
		t.Fatalf("save: %d %s", code, body)
	}
	want := board.Project{Key: "NB", Name: "Board", LeaseMinutes: 90, MaxActive: 2, RefuseOverlap: true, Folder: dir}
	if got, _ := projectNamed(t, b, "NB"); got != want {
		t.Fatalf("stored %+v, want %+v", got, want)
	}

	// An unticked box is sent as nothing, and means "off". An empty
	// folder stops BOARD.md.
	form.Del("refuse_overlap")
	form.Set("folder", "")
	postH(t, srv.URL+"/p/NB/settings", csrf, form)
	if got, _ := projectNamed(t, b, "NB"); got.RefuseOverlap || got.Folder != "" {
		t.Fatalf("after unticking: %+v", got)
	}

	// A bad value changes nothing at all.
	before, _ := projectNamed(t, b, "NB")
	code, _, body = postH(t, srv.URL+"/p/NB/settings", csrf, url.Values{
		"name": {"Changed"}, "lease_minutes": {"-4"}, "max_active": {"1"},
	})
	if code != 200 || !strings.Contains(body, `class="error"`) || strings.Contains(body, "Saved.") {
		t.Fatalf("bad lease: %d %s", code, body)
	}
	if got, _ := projectNamed(t, b, "NB"); got != before {
		t.Fatalf("bad form changed the project to %+v", got)
	}
}

var tokenRe = regexp.MustCompile(`<code id="new-token">(nb_[A-Za-z0-9_-]+)</code>`) // privacy-ok: a pattern, not a secret

func TestTokensPage(t *testing.T) {
	b, srv := newUI(t)
	csrf := homeCSRF(t, srv.URL)

	code, _, body := get(t, srv.URL+"/tokens")
	if code != 200 || !strings.Contains(body, "No tokens yet.") {
		t.Fatalf("empty tokens page: %d %s", code, body)
	}

	code, h, body := postH(t, srv.URL+"/tokens", csrf, url.Values{"agent": {" claude "}})
	m := tokenRe.FindStringSubmatch(body)
	if code != 200 || m == nil {
		t.Fatalf("issue: %d %s", code, body)
	}
	if h.Get("Cache-Control") != "no-store" {
		t.Fatalf("token response Cache-Control = %q, want no-store", h.Get("Cache-Control"))
	}
	if agent, err := b.AgentForToken(ctx, m[1]); err != nil || agent != "claude" {
		t.Fatalf("issued token belongs to %q, %v", agent, err)
	}
	// Shown once: the page doesn't show it again.
	if _, _, again := get(t, srv.URL+"/tokens"); strings.Contains(again, m[1]) || !strings.Contains(again, "<td>claude</td>") {
		t.Fatalf("tokens page after issuing: %s", again)
	}
	// One token per agent.
	if _, _, body := postH(t, srv.URL+"/tokens", csrf, url.Values{"agent": {"claude"}}); !strings.Contains(body, "revoke it first") {
		t.Fatalf("second token: %s", body)
	}

	_, _, body = postH(t, srv.URL+"/tokens/revoke", csrf, url.Values{"agent": {"claude"}})
	if !strings.Contains(body, "Revoked the token for claude") {
		t.Fatalf("revoke: %s", body)
	}
	if _, err := b.AgentForToken(ctx, m[1]); err == nil {
		t.Fatal("revoked token still works")
	}
	if _, _, body := postH(t, srv.URL+"/tokens/revoke", csrf, url.Values{"agent": {"claude"}}); !strings.Contains(body, `class="error"`) {
		t.Fatalf("revoking twice: %s", body)
	}
}

// Every setup change needs the CSRF value, like the board's buttons.
func TestSetupChangesNeedCSRF(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	if _, err := b.IssueToken(ctx, person, "nyx"); err != nil {
		t.Fatal(err)
	}
	for path, form := range map[string]url.Values{
		"/projects":      {"key": {"EVIL"}},
		"/p/NB/settings": {"lease_minutes": {"5000"}},
		"/tokens":        {"agent": {"evil"}},
		"/tokens/revoke": {"agent": {"nyx"}},
	} {
		if code, _ := post(t, srv.URL+path, "", form); code != http.StatusForbidden {
			t.Errorf("%s without CSRF: %d", path, code)
		}
		if code, _ := post(t, srv.URL+path, "wrong", form); code != http.StatusForbidden {
			t.Errorf("%s with a wrong CSRF value: %d", path, code)
		}
	}
	if _, ok := projectNamed(t, b, "EVIL"); ok {
		t.Error("project created without CSRF")
	}
	if p, _ := projectNamed(t, b, "NB"); p.LeaseMinutes != 30 {
		t.Error("settings changed without CSRF")
	}
	tokens, _ := b.ListTokens(ctx, person)
	if len(tokens) != 1 || tokens[0].Agent != "nyx" {
		t.Errorf("tokens changed without CSRF: %+v", tokens)
	}
}
