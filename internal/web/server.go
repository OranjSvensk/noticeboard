// Package web is the person's side of noticeboard: the browser UI on its
// own port, separate from the agent endpoint. Agent tokens mean nothing
// here, and nothing here is reachable from the agent port.
package web

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/fnv"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/OranjSvensk/noticeboard/internal/board"
	webfiles "github.com/OranjSvensk/noticeboard/web"
)

// Options tune the UI. The zero value is fine.
type Options struct {
	// Done, when closed, ends open live-update streams so the server can
	// shut down.
	Done <-chan struct{}
	// Heartbeat is how often an idle live-update stream sends a comment to
	// keep the connection open. Zero means 25 seconds.
	Heartbeat time.Duration
	// Now is the clock used for lease countdowns. Nil means time.Now.
	Now func() time.Time
	// Logf receives errors. Nil means the standard logger.
	Logf func(format string, args ...any)
}

type server struct {
	b    *board.Board
	tmpl *template.Template
	opts Options
	// csrf is a random value made at start. Pages carry it, and every
	// change must send it back in a header (see guardChanges).
	csrf string
}

// person is who every UI request acts as: in 0.x, one person on one
// machine.
var person = board.PersonActor()

// NewHandler returns the UI handler.
func NewHandler(b *board.Board, opts Options) (http.Handler, error) {
	if opts.Heartbeat == 0 {
		opts.Heartbeat = 25 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	s := &server{b: b, opts: opts, csrf: base64.RawURLEncoding.EncodeToString(raw)}
	tmpl, err := template.New("").Funcs(template.FuncMap{
		"hue":         hue,
		"rfc3339":     func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
		"clock":       func(t time.Time) string { return t.Local().Format("Jan 2 15:04") },
		"leaseLeft":   s.leaseLeft,
		"statusTitle": statusTitle,
		"join":        strings.Join,
		"dropTargets": dropTargets,
	}).ParseFS(webfiles.Templates, "templates/*.html")
	if err != nil {
		return nil, err
	}
	s.tmpl = tmpl

	static, err := fs.Sub(webfiles.Static, "static")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /p/{key}", s.page)
	mux.HandleFunc("GET /p/{key}/board", s.boardFragment)
	mux.HandleFunc("GET /b/{id}", s.detail)
	mux.HandleFunc("GET /events", s.events)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /p/{key}/new", s.newForm)
	mux.HandleFunc("POST /p/{key}/bounties", s.create)
	mux.HandleFunc("POST /b/{id}/act", s.act)
	// Setup pages (manage.go).
	mux.HandleFunc("GET /overview", s.overviewFragment)
	mux.HandleFunc("POST /projects", s.addProject)
	mux.HandleFunc("GET /p/{key}/settings", s.settings)
	mux.HandleFunc("POST /p/{key}/settings", s.saveSettings)
	mux.HandleFunc("GET /tokens", s.tokensPage)
	mux.HandleFunc("POST /tokens", s.issueToken)
	mux.HandleFunc("POST /tokens/revoke", s.revokeToken)
	return loopbackOnly(secure(s.guardChanges(mux))), nil
}

// guardChanges protects every request that changes something (anything
// but GET and HEAD) from other web pages (cross-site request forgery):
//
//   - The request must carry the page's CSRF value in X-CSRF-Token. A page
//     on another site can't read it, and can't set custom headers on a
//     request to here without a permission check this server never grants.
//   - If the browser says where the request came from (Sec-Fetch-Site or
//     Origin), it must be this same site.
func (s *server) guardChanges(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
			http.Error(w, "cross-site request refused", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host != r.Host {
				http.Error(w, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
		got := r.Header.Get("X-CSRF-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.csrf)) != 1 {
			http.Error(w, "missing or wrong CSRF token; reload the page", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackOnly refuses any request whose Host isn't a loopback name. A web
// page elsewhere could point its own domain name at 127.0.0.1 (DNS
// rebinding) and then read the board; its requests would carry its own
// name, so they are refused here.
func loopbackOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			http.Error(w, "noticeboard only answers on 127.0.0.1, ::1 or localhost", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// secure adds headers that keep the UI from being framed, sniffed or
// running anything but its own scripts.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; "+
			"img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) page(w http.ResponseWriter, r *http.Request) {
	data, ok := s.load(w, r)
	if !ok {
		return
	}
	s.render(w, "page", data)
}

func (s *server) boardFragment(w http.ResponseWriter, r *http.Request) {
	data, ok := s.load(w, r)
	if !ok {
		return
	}
	s.render(w, "board", data)
}

func (s *server) detail(w http.ResponseWriter, r *http.Request) {
	s.renderDetail(w, r, r.PathValue("id"), "")
}

// moveButton is one action button in the detail panel.
type moveButton struct {
	To    board.Status
	Label string
}

type detailData struct {
	Bounty *board.Bounty
	Notes  []board.Note
	Moves  []moveButton
	// CanAssign is true for an open bounty; Agents fills the suggestions.
	CanAssign bool
	Agents    []string
	// Error, if set, is shown at the top of the panel.
	Error string
}

// moveLabel names a move the way a person thinks of it.
func moveLabel(from, to board.Status) string {
	switch to {
	case board.StatusOpen:
		if from == board.StatusProposed {
			return "Approve"
		}
		return "Release"
	case board.StatusInProgress:
		switch from {
		case board.StatusNeedsReview:
			return "Send back"
		case board.StatusBlocked:
			return "Resume"
		}
		return "Start"
	case board.StatusNeedsReview:
		return "Ready for review"
	case board.StatusDone:
		return "Accept"
	case board.StatusBlocked:
		return "Block"
	case board.StatusCancelled:
		return "Cancel"
	}
	return statusTitle(to)
}

func (s *server) renderDetail(w http.ResponseWriter, r *http.Request, id, message string) {
	ctx := r.Context()
	b, notes, err := s.b.Get(ctx, person, id)
	if errors.Is(err, board.ErrNotFound) {
		http.Error(w, "no such bounty", http.StatusNotFound)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	d := detailData{Bounty: b, Notes: notes, Error: message, CanAssign: b.Status == board.StatusOpen}
	for _, to := range board.Moves(person, b) {
		d.Moves = append(d.Moves, moveButton{to, moveLabel(b.Status, to)})
	}
	if d.CanAssign {
		if tokens, err := s.b.ListTokens(ctx, person); err == nil {
			for _, t := range tokens {
				d.Agents = append(d.Agents, t.Agent)
			}
		}
	}
	s.render(w, "detail", d)
}

// act handles every button in the detail panel. The form says what to do:
// to=<status> moves, to=assign assigns, and an empty to adds a note.
func (s *server) act(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	version, _ := strconv.ParseInt(r.PostForm.Get("version"), 10, 64)
	note := r.PostForm.Get("note")
	ctx := r.Context()

	var err error
	switch to := r.PostForm.Get("to"); to {
	case "":
		_, err = s.b.AddNote(ctx, person, id, note)
	case "assign":
		_, err = s.b.Assign(ctx, person, id, strings.TrimSpace(r.PostForm.Get("agent")), version)
	default:
		_, err = s.b.Move(ctx, person, id, board.Status(to), note, version)
	}
	// A drag-and-drop that worked needs no panel: the board refreshes and
	// the card shows up in its new column. One that didn't opens the
	// card with the reason, and the card stays where it was.
	if err == nil && r.PostForm.Get("drag") == "1" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.renderDetail(w, r, id, s.message(err))
}

// dropTargets lists, space-separated, the columns a person may drag a card
// to. The page only uses it to highlight columns while dragging; the board
// still decides every drop. Dropping an open card on Claimed opens its
// Assign form, since a claim needs an agent.
func dropTargets(b *board.Bounty) string {
	var out []string
	if b.Status == board.StatusOpen {
		out = append(out, string(board.StatusClaimed))
	}
	for _, to := range board.Moves(person, b) {
		out = append(out, string(to))
	}
	return strings.Join(out, " ")
}

// message turns a board error into text for the person. Unexpected
// errors are logged and replaced by a plain message.
func (s *server) message(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, board.ErrStaleVersion):
		return "This bounty changed since you opened it. Here is the current version; try again if it still applies."
	}
	for _, e := range []error{board.ErrNotFound, board.ErrInvalid, board.ErrNotAllowed,
		board.ErrAlreadyClaimed, board.ErrTooManyClaims, board.ErrDependencies, board.ErrScopeOverlap} {
		if errors.Is(err, e) {
			return err.Error()
		}
	}
	s.opts.Logf("ui: %v", err)
	return "Something went wrong; the board logged the details."
}

type newFormData struct {
	Project string
	Form    url.Values
	Error   string
}

func (s *server) newForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, "newform", newFormData{Project: r.PathValue("key"), Form: url.Values{}})
}

// create posts a new bounty straight to open, as a person does.
func (s *server) create(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f := r.PostForm
	b, err := s.b.Create(r.Context(), person, board.NewBounty{
		Project:     r.PathValue("key"),
		Title:       f.Get("title"),
		Description: f.Get("description"),
		Priority:    board.Priority(f.Get("priority")),
		Labels:      splitList(f.Get("labels")),
		Scope:       splitList(f.Get("scope")),
		DependsOn:   splitList(f.Get("depends_on")),
		Parent:      strings.TrimSpace(f.Get("parent")),
	})
	if err != nil {
		s.render(w, "newform", newFormData{Project: r.PathValue("key"), Form: f, Error: s.message(err)})
		return
	}
	s.renderDetail(w, r, b.ID, "")
}

// splitList reads "a, b c" as [a b c].
func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' })
}

// events streams a "change" event after every board change. The page then
// reloads the fragments it shows.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")

	ch, stop := s.b.Subscribe()
	defer stop()
	fmt.Fprint(w, "retry: 3000\n\n")
	fl.Flush()

	beat := time.NewTicker(s.opts.Heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.opts.Done:
			return
		case <-ch:
			fmt.Fprint(w, "event: change\ndata: {}\n\n")
		case <-beat.C:
			fmt.Fprint(w, ": ping\n\n")
		}
		fl.Flush()
	}
}

type filterData struct{ Agent, Label, Priority string }

type column struct {
	Status board.Status
	Title  string
	Cards  []*board.Bounty
}

type pageData struct {
	CSRF string
	// View picks the page's main part: "board" (one project), "overview"
	// (all projects) or "tokens".
	View string
	// Rows and Add fill the overview; TokenView fills the tokens page.
	Rows       []projectRow
	Add        addProjectData
	TokenView  tokensData
	Projects   []board.Project
	Project    board.Project
	Filter     filterData
	Agents     []string
	Labels     []string
	Priorities []string
	Columns    []column
	Lane       []column
	LaneCount  int
}

var (
	mainColumns = []board.Status{board.StatusProposed, board.StatusOpen, board.StatusClaimed,
		board.StatusInProgress, board.StatusNeedsReview, board.StatusDone}
	laneColumns = []board.Status{board.StatusBlocked, board.StatusCancelled}
)

// load reads one project's board and applies the filters in the query.
// The filter menus list every agent and label on the board, so a filter
// never hides the way back.
func (s *server) load(w http.ResponseWriter, r *http.Request) (pageData, bool) {
	ctx := r.Context()
	key := r.PathValue("key")
	projects, err := s.b.ListProjects(ctx, person)
	if err != nil {
		s.fail(w, err)
		return pageData{}, false
	}
	data := pageData{CSRF: s.csrf, View: "board", Projects: projects, Priorities: []string{"high", "normal", "low"}}
	for _, p := range projects {
		if p.Key == key {
			data.Project = p
		}
	}
	if data.Project.Key == "" {
		http.Error(w, "no such project", http.StatusNotFound)
		return pageData{}, false
	}
	q := r.URL.Query()
	data.Filter = filterData{Agent: q.Get("agent"), Label: q.Get("label"), Priority: q.Get("priority")}

	all, err := s.b.List(ctx, person, board.Filter{Project: key})
	if err != nil {
		s.fail(w, err)
		return pageData{}, false
	}
	agents, labels := map[string]bool{}, map[string]bool{}
	byStatus := map[board.Status][]*board.Bounty{}
	for _, b := range all {
		if b.ClaimedBy != "" {
			agents[b.ClaimedBy] = true
		}
		if b.CreatedBy != "human" {
			agents[b.CreatedBy] = true
		}
		for _, l := range b.Labels {
			labels[l] = true
		}
		if data.Filter.matches(b) {
			byStatus[b.Status] = append(byStatus[b.Status], b)
		}
	}
	data.Agents, data.Labels = sortedKeys(agents), sortedKeys(labels)
	for _, st := range mainColumns {
		data.Columns = append(data.Columns, column{st, statusTitle(st), byStatus[st]})
	}
	for _, st := range laneColumns {
		data.Lane = append(data.Lane, column{st, statusTitle(st), byStatus[st]})
		data.LaneCount += len(byStatus[st])
	}
	return data, true
}

func (f filterData) matches(b *board.Bounty) bool {
	if f.Agent != "" && b.ClaimedBy != f.Agent && b.CreatedBy != f.Agent {
		return false
	}
	if f.Priority != "" && string(b.Priority) != f.Priority {
		return false
	}
	if f.Label != "" {
		found := false
		for _, l := range b.Labels {
			found = found || l == f.Label
		}
		if !found {
			return false
		}
	}
	return true
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// render executes a template into a buffer first, so a template error
// becomes a clean 500 instead of half a page.
func (s *server) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

func (s *server) fail(w http.ResponseWriter, err error) {
	s.opts.Logf("ui: %v", err)
	http.Error(w, "internal error; the board logged the details", http.StatusInternalServerError)
}

func (s *server) leaseLeft(t time.Time) string {
	d := t.Sub(s.opts.Now())
	switch {
	case d <= 0:
		return "lapsing"
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d h left", int(d.Round(time.Hour).Hours()))
	}
	return fmt.Sprintf("%d min left", int((d+time.Minute-1)/time.Minute))
}

// hue picks one of 12 colours for an agent name, the same every time.
func hue(name string) int {
	h := fnv.New32a()
	h.Write([]byte(name))
	return int(h.Sum32() % 12)
}

func statusTitle(s board.Status) string {
	switch s {
	case board.StatusInProgress:
		return "In progress"
	case board.StatusNeedsReview:
		return "Needs review"
	}
	str := string(s)
	if str == "" {
		return ""
	}
	return strings.ToUpper(str[:1]) + str[1:]
}
