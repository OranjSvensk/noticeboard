package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

var csrfRe = regexp.MustCompile(`"X-CSRF-Token": "([A-Za-z0-9_-]+)"`) // privacy-ok: a pattern, not a secret

// csrfToken reads the CSRF value the page hands the browser.
func csrfToken(t *testing.T, base string) string {
	t.Helper()
	_, _, body := get(t, base+"/p/NB")
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no CSRF value in the page")
	}
	return m[1]
}

// post sends a form the way the page does. headers are extra headers, as
// pairs.
func post(t *testing.T, target, csrf string, form url.Values, headers ...string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

func version(t *testing.T, b *board.Board, id string) string {
	t.Helper()
	bt, _, err := b.Get(ctx, person, id)
	if err != nil {
		t.Fatal(err)
	}
	return strconv.FormatInt(bt.Version, 10)
}

func status(t *testing.T, b *board.Board, id string) board.Status {
	t.Helper()
	bt, _, err := b.Get(ctx, person, id)
	if err != nil {
		t.Fatal(err)
	}
	return bt.Status
}

func TestCSRFGuard(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	tok := csrfToken(t, srv.URL)
	form := url.Values{"to": {"cancelled"}}
	target := srv.URL + "/b/NB-2/act"

	cases := []struct {
		name    string
		csrf    string
		headers []string
	}{
		{"no token", "", nil},
		{"wrong token", tok + "x", nil},
		{"cross-site fetch", tok, []string{"Sec-Fetch-Site", "cross-site"}},
		{"same-site but other origin", tok, []string{"Sec-Fetch-Site", "same-site"}},
		{"foreign Origin", tok, []string{"Origin", "http://evil.example"}},
	}
	for _, c := range cases {
		if code, _ := post(t, target, c.csrf, form, c.headers...); code != http.StatusForbidden {
			t.Errorf("%s: got %d, want 403", c.name, code)
		}
	}
	if status(t, b, "NB-2") != board.StatusOpen {
		t.Fatal("a refused request changed the board")
	}

	// The real thing, as the page sends it, goes through.
	u, _ := url.Parse(srv.URL)
	code, _ := post(t, target, tok, form, "Sec-Fetch-Site", "same-origin", "Origin", "http://"+u.Host)
	if code != 200 || status(t, b, "NB-2") != board.StatusCancelled {
		t.Fatalf("good request: %d, status %s", code, status(t, b, "NB-2"))
	}
}

func TestPersonFlow(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	tok := csrfToken(t, srv.URL)
	if _, err := b.IssueToken(ctx, person, "nyx"); err != nil {
		t.Fatal(err)
	}

	// Post a bounty; titles are escaped on the way back.
	code, body := post(t, srv.URL+"/p/NB/bounties", tok, url.Values{
		"title": {"New <i>thing</i>"}, "priority": {"high"}, "labels": {"ui, docs"}, "depends_on": {"NB-1"},
	})
	if code != 200 || !strings.Contains(body, "NB-4") || !strings.Contains(body, "New &lt;i&gt;thing&lt;/i&gt;") {
		t.Fatalf("post: %d %s", code, body)
	}
	bt, _, _ := b.Get(ctx, person, "NB-4")
	if bt.Status != board.StatusOpen || bt.Priority != board.PriorityHigh || len(bt.Labels) != 2 || len(bt.DependsOn) != 1 {
		t.Fatalf("posted bounty: %+v", bt)
	}
	// A bad post shows the form again with the error and the typed values.
	code, body = post(t, srv.URL+"/p/NB/bounties", tok, url.Values{"title": {" "}, "labels": {"kept"}})
	if code != 200 || !strings.Contains(body, "title is empty") || !strings.Contains(body, `value="kept"`) {
		t.Fatalf("bad post: %d %s", code, body)
	}

	// Approve wren's proposal (NB-3), then assign it to nyx.
	act := func(id string, form url.Values) string {
		t.Helper()
		form.Set("version", version(t, b, id))
		code, body := post(t, srv.URL+"/b/"+id+"/act", tok, form)
		if code != 200 {
			t.Fatalf("%s %v: %d", id, form, code)
		}
		return body
	}
	_, _, body = get(t, srv.URL+"/b/NB-3")
	if !strings.Contains(body, `value="open">Approve`) {
		t.Fatalf("no Approve button on a proposal: %s", body)
	}
	act("NB-3", url.Values{"to": {"open"}})
	body = act("NB-3", url.Values{"to": {"assign"}, "agent": {"nyx"}})
	if status(t, b, "NB-3") != board.StatusClaimed || !strings.Contains(body, "Assigned to nyx.") {
		t.Fatalf("assign: %s", status(t, b, "NB-3"))
	}

	// Walk NB-1 (held by wren) through review and accept it.
	act("NB-1", url.Values{"to": {"in_progress"}})
	body = act("NB-1", url.Values{"to": {"needs_review"}})
	if !strings.Contains(body, ">Accept<") || !strings.Contains(body, ">Send back<") {
		t.Fatalf("review buttons missing: %s", body)
	}
	act("NB-1", url.Values{"to": {"done"}})
	if status(t, b, "NB-1") != board.StatusDone {
		t.Fatalf("accept: %s", status(t, b, "NB-1"))
	}

	// Notes, and the rule that blocking needs one.
	body = act("NB-3", url.Values{"to": {""}, "note": {"please start with the tests"}})
	if !strings.Contains(body, "please start with the tests") {
		t.Fatal("note not shown")
	}
	body = act("NB-3", url.Values{"to": {"blocked"}})
	if !strings.Contains(body, `class="error"`) || status(t, b, "NB-3") != board.StatusClaimed {
		t.Fatalf("block without a note: %s", status(t, b, "NB-3"))
	}
}

// A button pressed on an old view is refused, and the panel shows the
// current version with a message.
func TestStaleViewRefused(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	tok := csrfToken(t, srv.URL)
	old := version(t, b, "NB-2")
	if _, err := b.AddNote(ctx, person, "NB-2", "someone else got here first"); err != nil {
		t.Fatal(err)
	}
	code, body := post(t, srv.URL+"/b/NB-2/act", tok, url.Values{"to": {"cancelled"}, "version": {old}})
	if code != 200 || !strings.Contains(body, "changed since you opened it") || !strings.Contains(body, "someone else got here first") {
		t.Fatalf("stale: %d %s", code, body)
	}
	if status(t, b, "NB-2") != board.StatusOpen {
		t.Fatal("stale request changed the board")
	}
}

// The panel never offers a move the person may not make.
func TestOnlyAllowedButtons(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	_, _, body := get(t, srv.URL+"/b/NB-1") // claimed by wren
	for _, bad := range []string{`value="done"`, `value="needs_review"`, `value="assign"`} {
		if strings.Contains(body, bad) {
			t.Errorf("claimed bounty offers %s", bad)
		}
	}
	for _, good := range []string{">Start<", ">Release<", ">Block<", ">Cancel<"} {
		if !strings.Contains(body, good) {
			t.Errorf("claimed bounty lacks %s", good)
		}
	}
}
