package web

// The person's setup pages: the projects overview (with Add project), a
// project's settings, and agent tokens. Everything here is person-only and
// goes through the same CSRF guard as the board's buttons.

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

// countCell is one status's card count in the overview.
type countCell struct {
	Status board.Status
	Title  string
	N      int
}

// projectRow is one project on the overview.
type projectRow struct {
	Project board.Project
	Counts  []countCell
	Total   int
}

type addProjectData struct {
	Form  map[string]string
	Error string
}

func (s *server) home(w http.ResponseWriter, r *http.Request) {
	data, ok := s.overviewData(w, r)
	if !ok {
		return
	}
	data.View = "overview"
	s.render(w, "page", data)
}

// overviewFragment is the overview table alone, for live updates.
func (s *server) overviewFragment(w http.ResponseWriter, r *http.Request) {
	data, ok := s.overviewData(w, r)
	if !ok {
		return
	}
	s.render(w, "overview", data)
}

func (s *server) overviewData(w http.ResponseWriter, r *http.Request) (pageData, bool) {
	ctx := r.Context()
	projects, err := s.b.ListProjects(ctx, person)
	if err != nil {
		s.fail(w, err)
		return pageData{}, false
	}
	data := pageData{CSRF: s.csrf, Projects: projects, Add: addProjectData{Form: map[string]string{}}}
	all := append(append([]board.Status{}, mainColumns...), laneColumns...)
	for _, p := range projects {
		bounties, err := s.b.List(ctx, person, board.Filter{Project: p.Key})
		if err != nil {
			s.fail(w, err)
			return pageData{}, false
		}
		n := map[board.Status]int{}
		for _, b := range bounties {
			n[b.Status]++
		}
		row := projectRow{Project: p, Total: len(bounties)}
		for _, st := range all {
			row.Counts = append(row.Counts, countCell{st, statusTitle(st), n[st]})
		}
		data.Rows = append(data.Rows, row)
	}
	return data, true
}

// addProject creates a project from the overview's form, then sends the
// browser to its board.
func (s *server) addProject(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f := r.PostForm
	form := map[string]string{}
	for _, k := range []string{"key", "name", "lease_minutes", "max_active", "folder"} {
		form[k] = f.Get(k)
	}
	if f.Has("refuse_overlap") {
		form["refuse_overlap"] = "on"
	}
	fail := func(err error) {
		s.render(w, "addproject", addProjectData{Form: form, Error: s.message(err)})
	}

	p := board.Project{
		Key:           strings.ToUpper(strings.TrimSpace(f.Get("key"))),
		Name:          f.Get("name"),
		RefuseOverlap: f.Has("refuse_overlap"),
	}
	var err error
	if p.LeaseMinutes, err = intField(f.Get("lease_minutes"), "Lease minutes"); err != nil {
		fail(err)
		return
	}
	if p.MaxActive, err = intField(f.Get("max_active"), "Claims per agent"); err != nil {
		fail(err)
		return
	}
	if p.Folder, err = checkFolder(f.Get("folder")); err != nil {
		fail(err)
		return
	}
	if p, err = s.b.CreateProject(r.Context(), person, p); err != nil {
		fail(err)
		return
	}
	// htmx follows this header with a full page load.
	w.Header().Set("HX-Redirect", "/p/"+p.Key)
	w.WriteHeader(http.StatusNoContent)
}

type settingsData struct {
	Project board.Project
	Saved   bool
	Error   string
}

func (s *server) settings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.findProject(w, r)
	if !ok {
		return
	}
	s.render(w, "settings", settingsData{Project: p})
}

// saveSettings sets every field the form shows, in one change.
func (s *server) saveSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := s.findProject(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f := r.PostForm
	// On a bad value, show the form as the person typed it.
	typed := p
	typed.Name = f.Get("name")
	typed.Folder = f.Get("folder")
	typed.RefuseOverlap = f.Has("refuse_overlap")
	fail := func(err error) {
		s.render(w, "settings", settingsData{Project: typed, Error: s.message(err)})
	}

	name, refuse := f.Get("name"), f.Has("refuse_overlap")
	lease, err := intField(f.Get("lease_minutes"), "Lease minutes")
	if err != nil {
		fail(err)
		return
	}
	maxActive, err := intField(f.Get("max_active"), "Claims per agent")
	if err != nil {
		fail(err)
		return
	}
	folder, err := checkFolder(f.Get("folder"))
	if err != nil {
		fail(err)
		return
	}
	saved, err := s.b.SetProjectSettings(r.Context(), person, p.Key, board.ProjectSettings{
		Name: &name, LeaseMinutes: &lease, MaxActive: &maxActive, RefuseOverlap: &refuse, Folder: &folder,
	})
	if err != nil {
		fail(err)
		return
	}
	s.render(w, "settings", settingsData{Project: saved, Saved: true})
}

func (s *server) findProject(w http.ResponseWriter, r *http.Request) (board.Project, bool) {
	projects, err := s.b.ListProjects(r.Context(), person)
	if err != nil {
		s.fail(w, err)
		return board.Project{}, false
	}
	for _, p := range projects {
		if p.Key == r.PathValue("key") {
			return p, true
		}
	}
	http.Error(w, "no such project", http.StatusNotFound)
	return board.Project{}, false
}

// intField reads a whole number from a form. Empty means zero, which the
// board reads as "the default".
func intField(v, label string) (int, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%w: %s must be a whole number", board.ErrInvalid, label)
	}
	return n, nil
}

// checkFolder accepts an absolute path to a folder that exists, or "" for
// no BOARD.md. A browser form makes the server write a file into this
// folder, so it gets the same checks as the terminal command, and a
// relative path is refused: it would depend on where serve was started.
func checkFolder(f string) (string, error) {
	f = strings.TrimSpace(f)
	if f == "" {
		return "", nil
	}
	if !filepath.IsAbs(f) {
		return "", fmt.Errorf("%w: folder must be a full path, like C:\\Users\\Example\\my-project", board.ErrInvalid)
	}
	f = filepath.Clean(f)
	if st, err := os.Stat(f); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%w: folder %s doesn't exist", board.ErrInvalid, f)
	}
	return f, nil
}

type tokensData struct {
	Tokens []board.TokenInfo
	// NewAgent and NewToken are set once, right after a token is issued.
	// The token is in this one response and nowhere else.
	NewAgent, NewToken string
	// Revoked names the agent whose token was just revoked.
	Revoked string
	Error   string
}

func (s *server) tokensPage(w http.ResponseWriter, r *http.Request) {
	projects, err := s.b.ListProjects(r.Context(), person)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := pageData{CSRF: s.csrf, Projects: projects, View: "tokens"}
	if data.TokenView.Tokens, err = s.b.ListTokens(r.Context(), person); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, "page", data)
}

func (s *server) renderTokens(w http.ResponseWriter, r *http.Request, d tokensData) {
	tokens, err := s.b.ListTokens(r.Context(), person)
	if err != nil {
		s.fail(w, err)
		return
	}
	d.Tokens = tokens
	s.render(w, "tokens", d)
}

func (s *server) issueToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	agent := strings.TrimSpace(r.PostForm.Get("agent"))
	token, err := s.b.IssueToken(r.Context(), person, agent)
	if err != nil {
		s.renderTokens(w, r, tokensData{Error: s.message(err)})
		return
	}
	s.renderTokens(w, r, tokensData{NewAgent: agent, NewToken: token})
}

func (s *server) revokeToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	agent := r.PostForm.Get("agent")
	if err := s.b.RevokeToken(r.Context(), person, agent); err != nil {
		s.renderTokens(w, r, tokensData{Error: s.message(err)})
		return
	}
	s.renderTokens(w, r, tokensData{Revoked: agent})
}
