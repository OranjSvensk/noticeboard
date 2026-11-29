package board_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

func ptr[T any](v T) *T { return &v }

func project(t *testing.T, b *board.Board, key string) board.Project {
	t.Helper()
	for _, p := range must[[]board.Project](t)(b.ListProjects(ctx, person)) {
		if p.Key == key {
			return p
		}
	}
	t.Fatalf("no project %s", key)
	return board.Project{}
}

func TestSettingsOnlyByAPerson(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	_, err := b.SetProjectSettings(ctx, wren, "NB", board.ProjectSettings{LeaseMinutes: ptr(600)})
	wantErr(t, err, board.ErrNotAllowed)
	if p := project(t, b, "NB"); p.LeaseMinutes != 30 {
		t.Fatalf("an agent changed the lease to %d", p.LeaseMinutes)
	}
	_, err = b.SetProjectSettings(ctx, person, "ZZ", board.ProjectSettings{LeaseMinutes: ptr(10)})
	wantErr(t, err, board.ErrNotFound)
}

func TestSettingsChangeOnlyWhatIsGiven(t *testing.T) {
	b, _, _ := newBoard(t, 3)
	got := must[board.Project](t)(b.SetProjectSettings(ctx, person, "NB", board.ProjectSettings{LeaseMinutes: ptr(45)}))
	want := board.Project{Key: "NB", Name: "noticeboard", LeaseMinutes: 45, MaxActive: 3}
	if got != want {
		t.Fatalf("returned %+v, want %+v", got, want)
	}
	if p := project(t, b, "NB"); p != want {
		t.Fatalf("stored %+v, want %+v", p, want)
	}

	dir := t.TempDir()
	must[board.Project](t)(b.SetProjectSettings(ctx, person, "NB", board.ProjectSettings{
		Name: ptr("  Board  "), MaxActive: ptr(-7), RefuseOverlap: ptr(true), Folder: ptr(dir),
	}))
	want = board.Project{Key: "NB", Name: "Board", LeaseMinutes: 45, MaxActive: -1, RefuseOverlap: true, Folder: dir}
	if p := project(t, b, "NB"); p != want {
		t.Fatalf("stored %+v, want %+v", p, want)
	}

	// Zero means the default, and an empty name falls back to the key,
	// the same as at creation.
	must[board.Project](t)(b.SetProjectSettings(ctx, person, "NB", board.ProjectSettings{
		Name: ptr(""), LeaseMinutes: ptr(0), MaxActive: ptr(0), Folder: ptr(""),
	}))
	want = board.Project{Key: "NB", Name: "NB", LeaseMinutes: 30, MaxActive: 1, RefuseOverlap: true}
	if p := project(t, b, "NB"); p != want {
		t.Fatalf("stored %+v, want %+v", p, want)
	}
}

func TestBadSettingsChangeNothing(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	before := project(t, b, "NB")
	bad := map[string]board.ProjectSettings{
		"negative lease":  {LeaseMinutes: ptr(-5)},
		"lease past week": {LeaseMinutes: ptr(7*24*60 + 1)},
		"relative folder": {Folder: ptr(filepath.Join("some", "dir"))},
		"long name":       {Name: ptr(strings.Repeat("x", 101))},
	}
	for name, s := range bad {
		// Each bad change also carries a good one, which must not land
		// either: the change is one step or nothing.
		s.RefuseOverlap = ptr(true)
		if _, err := b.SetProjectSettings(ctx, person, "NB", s); err == nil {
			t.Errorf("%s: accepted", name)
		} else {
			wantErr(t, err, board.ErrInvalid)
		}
	}
	if p := project(t, b, "NB"); p != before {
		t.Fatalf("project changed to %+v, want %+v", p, before)
	}
	// The same limits hold at creation.
	if _, err := b.CreateProject(ctx, person, board.Project{Key: "LONG", LeaseMinutes: 7*24*60 + 1}); err == nil {
		t.Fatal("CreateProject took a lease past a week")
	}
	if _, err := b.CreateProject(ctx, person, board.Project{Key: "REL", Folder: "relative"}); err == nil {
		t.Fatal("CreateProject took a relative folder")
	}
}

func TestNewLeaseAppliesToNextClaim(t *testing.T) {
	b, clock, _ := newBoard(t, -1)
	first := mustCreate(t, b, person, board.NewBounty{}).ID
	second := mustCreate(t, b, person, board.NewBounty{}).ID

	old := must[*board.Bounty](t)(b.Claim(ctx, wren, first)).LeaseExpires
	must[board.Project](t)(b.SetProjectSettings(ctx, person, "NB", board.ProjectSettings{LeaseMinutes: ptr(90)}))

	if bt, _ := must2(t, b, first); !bt.LeaseExpires.Equal(old) {
		t.Fatalf("running claim moved from %v to %v", old, bt.LeaseExpires)
	}
	next := must[*board.Bounty](t)(b.Claim(ctx, wren, second))
	if want := clock.Now().Add(90 * time.Minute); !next.LeaseExpires.Equal(want) {
		t.Fatalf("new claim's lease = %v, want %v", next.LeaseExpires, want)
	}
}

func TestClaimLimitAndOverlapTakeEffect(t *testing.T) {
	b, _, _ := newBoard(t, 0) // default: one active claim per agent
	a := mustCreate(t, b, person, board.NewBounty{Scope: []string{"internal/web/**"}}).ID
	c := mustCreate(t, b, person, board.NewBounty{Scope: []string{"internal/web/server.go"}}).ID
	must[*board.Bounty](t)(b.Claim(ctx, wren, a))
	_, err := b.Claim(ctx, wren, c)
	wantErr(t, err, board.ErrTooManyClaims)

	must[board.Project](t)(b.SetProjectSettings(ctx, person, "NB", board.ProjectSettings{RefuseOverlap: ptr(true)}))
	_, err = b.Claim(ctx, nyx, c)
	wantErr(t, err, board.ErrScopeOverlap)

	must[board.Project](t)(b.SetProjectSettings(ctx, person, "NB", board.ProjectSettings{
		RefuseOverlap: ptr(false), MaxActive: ptr(2),
	}))
	must[*board.Bounty](t)(b.Claim(ctx, wren, c))
}

func TestSettingsChangeIsSignalled(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	ch, stop := b.Subscribe()
	defer stop()
	must[board.Project](t)(b.SetProjectSettings(ctx, person, "NB", board.ProjectSettings{Name: ptr("x")}))
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("no change signal after a settings change")
	}
}

// must2 is Get without the notes.
func must2(t *testing.T, b *board.Board, id string) (*board.Bounty, []board.Note) {
	t.Helper()
	bt, notes, err := b.Get(ctx, person, id)
	if err != nil {
		t.Fatal(err)
	}
	return bt, notes
}
