package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

// Cards carry what the page needs to drag them: their status, version and
// the columns a person may move them to.
func TestCardsCarryDragData(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b) // NB-1 claimed by wren, NB-2 open, NB-3 proposed by wren
	_, _, body := get(t, srv.URL+"/p/NB/board")
	for id, want := range map[string]string{
		"NB-1": `data-status="claimed" data-version="` + version(t, b, "NB-1") + `" data-drop="open in_progress blocked cancelled"`,
		"NB-2": `data-status="open" data-version="` + version(t, b, "NB-2") + `" data-drop="claimed cancelled"`,
		"NB-3": `data-status="proposed" data-version="` + version(t, b, "NB-3") + `" data-drop="open cancelled"`,
	} {
		card := regexp.MustCompile(`(?s)<article[^>]*id="card-` + id + `"[^>]*>`).FindString(body)
		if !strings.Contains(card, `draggable="true"`) || !strings.Contains(card, want) {
			t.Errorf("%s: card tag %q lacks %q", id, card, want)
		}
	}
}

func TestDrop(t *testing.T) {
	b, srv := newUI(t)
	seed(t, b)
	csrf := csrfToken(t, srv.URL)
	drop := func(id, to, ver string) (int, string) {
		return post(t, srv.URL+"/b/"+id+"/act", csrf, url.Values{"to": {to}, "version": {ver}, "drag": {"1"}})
	}

	// A move the table allows: no panel, just done.
	code, body := drop("NB-1", "in_progress", version(t, b, "NB-1"))
	if code != http.StatusNoContent || body != "" {
		t.Fatalf("allowed drop: %d %q", code, body)
	}
	if st := status(t, b, "NB-1"); st != board.StatusInProgress {
		t.Fatalf("NB-1 is %s, want in_progress", st)
	}

	// Moves that aren't allowed or can't happen as a bare drop come back
	// as the card's panel with the reason, and change nothing.
	for name, c := range map[string]struct{ id, to, want string }{
		"not a move":      {"NB-2", "done", "not a move"},
		"skips claiming":  {"NB-2", "in_progress", "not a move"},
		"block needs why": {"NB-1", "blocked", "say what the bounty is blocked on"},
	} {
		before := status(t, b, c.id)
		code, body := drop(c.id, c.to, version(t, b, c.id))
		if code != http.StatusOK || !strings.Contains(body, `class="error"`) || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d %s", name, code, body)
		}
		if st := status(t, b, c.id); st != before {
			t.Errorf("%s: %s moved from %s to %s", name, c.id, before, st)
		}
	}

	// A drop based on an old view is refused, even if the move is allowed.
	old := version(t, b, "NB-1")
	if _, err := b.AddNote(ctx, wren, "NB-1", "still on it"); err != nil {
		t.Fatal(err)
	}
	code, body = drop("NB-1", "needs_review", old)
	if code != http.StatusOK || !strings.Contains(body, "changed since you opened it") {
		t.Fatalf("stale drop: %d %s", code, body)
	}
	if st := status(t, b, "NB-1"); st != board.StatusInProgress {
		t.Fatalf("stale drop moved NB-1 to %s", st)
	}

	// Without the drag flag, a button press still answers with the panel.
	code, body = post(t, srv.URL+"/b/NB-1/act", csrf, url.Values{"to": {"needs_review"}, "version": {version(t, b, "NB-1")}})
	if code != http.StatusOK || !strings.Contains(body, `class="detail-inner"`) {
		t.Fatalf("button press: %d %s", code, body)
	}

	// Drops need the CSRF value like everything else.
	if code, _ := post(t, srv.URL+"/b/NB-2/act", "", url.Values{"to": {"cancelled"}, "drag": {"1"}}); code != http.StatusForbidden {
		t.Fatalf("drop without CSRF: %d", code)
	}
	if st := status(t, b, "NB-2"); st != board.StatusOpen {
		t.Fatalf("NB-2 is %s after a drop without CSRF", st)
	}
}
