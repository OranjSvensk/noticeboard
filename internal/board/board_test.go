package board_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

var (
	ctx    = context.Background()
	person = board.PersonActor()
	wren   = board.AgentActor("wren")
	nyx    = board.AgentActor("nyx")
)

// fakeClock lets lease tests jump ahead instead of waiting.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
}

func openAt(t *testing.T, path string, clock board.Clock) *board.Board {
	t.Helper()
	b, err := board.Open(ctx, path, clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

// newBoard opens a fresh board with project NB. maxActive is passed through
// (0 means the default of one active claim per agent).
func newBoard(t *testing.T, maxActive int) (*board.Board, *fakeClock, string) {
	t.Helper()
	clock := newClock()
	path := filepath.Join(t.TempDir(), "board.db")
	b := openAt(t, path, clock)
	if _, err := b.CreateProject(ctx, person, board.Project{Key: "NB", Name: "noticeboard", MaxActive: maxActive}); err != nil {
		t.Fatal(err)
	}
	return b, clock, path
}

func mustCreate(t *testing.T, b *board.Board, a board.Actor, nb board.NewBounty) *board.Bounty {
	t.Helper()
	if nb.Project == "" {
		nb.Project = "NB"
	}
	if nb.Title == "" {
		nb.Title = "a task"
	}
	bt, err := b.Create(ctx, a, nb)
	if err != nil {
		t.Fatal(err)
	}
	return bt
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("got error %v, want %v", err, target)
	}
}

func TestCreateIDsAndProposedVisibility(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	one := mustCreate(t, b, person, board.NewBounty{Title: "by a person"})
	two := mustCreate(t, b, wren, board.NewBounty{Title: "proposed by wren"})

	if one.ID != "NB-1" || one.Status != board.StatusOpen || one.CreatedBy != "human" {
		t.Fatalf("person's bounty: %+v", one)
	}
	if two.ID != "NB-2" || two.Status != board.StatusProposed || two.CreatedBy != "wren" {
		t.Fatalf("agent's bounty: %+v", two)
	}

	count := func(a board.Actor) int {
		return len(must[[]*board.Bounty](t)(b.List(ctx, a, board.Filter{Project: "NB"})))
	}
	if got := count(person); got != 2 {
		t.Fatalf("person sees %d, want 2", got)
	}
	if got := count(wren); got != 2 {
		t.Fatalf("wren sees %d, want 2 (its own proposal too)", got)
	}
	if got := count(nyx); got != 1 {
		t.Fatalf("nyx sees %d, want 1 (no one else's proposal)", got)
	}
	_, _, err := b.Get(ctx, nyx, "NB-2")
	wantErr(t, err, board.ErrNotFound)

	// Approval makes it visible to everyone.
	must[*board.Bounty](t)(b.Move(ctx, person, "NB-2", board.StatusOpen, "", 0))
	if got := count(nyx); got != 2 {
		t.Fatalf("after approval nyx sees %d, want 2", got)
	}
}

func TestBadInput(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	for name, nb := range map[string]board.NewBounty{
		"empty title":     {Project: "NB", Title: "  "},
		"long title":      {Project: "NB", Title: strings.Repeat("x", 201)},
		"bad priority":    {Project: "NB", Title: "x", Priority: "urgent"},
		"missing dep":     {Project: "NB", Title: "x", DependsOn: []string{"NB-99"}},
		"missing parent":  {Project: "NB", Title: "x", Parent: "NB-99"},
		"unknown project": {Project: "ZZ", Title: "x"},
	} {
		if _, err := b.Create(ctx, person, nb); err == nil {
			t.Errorf("%s: created, want an error", name)
		}
	}
	if _, err := b.Create(ctx, board.AgentActor("human"), board.NewBounty{Project: "NB", Title: "x"}); err == nil {
		t.Error("agent named human: created, want an error")
	}
	if _, err := b.CreateProject(ctx, wren, board.Project{Key: "WR"}); !errors.Is(err, board.ErrNotAllowed) {
		t.Errorf("agent created a project: %v", err)
	}
	if _, err := b.CreateProject(ctx, person, board.Project{Key: "nb"}); !errors.Is(err, board.ErrInvalid) {
		t.Errorf("lowercase key: %v", err)
	}
}

// reach puts a new bounty in status s, held by wren where a holder makes
// sense. It returns the bounty's id.
func reach(t *testing.T, b *board.Board, s board.Status) string {
	t.Helper()
	if s == board.StatusProposed {
		return mustCreate(t, b, wren, board.NewBounty{}).ID
	}
	id := mustCreate(t, b, person, board.NewBounty{}).ID
	step := func(a board.Actor, to board.Status) {
		t.Helper()
		if _, err := b.Move(ctx, a, id, to, "because", 0); err != nil {
			t.Fatalf("reaching %s: %v", s, err)
		}
	}
	switch s {
	case board.StatusOpen:
	case board.StatusCancelled:
		step(person, board.StatusCancelled)
	default:
		must[*board.Bounty](t)(b.Claim(ctx, wren, id))
		switch s {
		case board.StatusClaimed:
		case board.StatusBlocked:
			step(wren, board.StatusBlocked)
		default:
			step(wren, board.StatusInProgress)
			if s == board.StatusInProgress {
				break
			}
			step(wren, board.StatusNeedsReview)
			if s == board.StatusDone {
				step(person, board.StatusDone)
			}
		}
	}
	return id
}

// TestMoveTable checks every from/to pair for a person, the holder and
// another agent against board-spec section 2, written out again here so
// the test doesn't just copy rules.go.
func TestMoveTable(t *testing.T) {
	const (
		P = 1 << iota // person may
		H             // holder may
	)
	type pair struct{ from, to board.Status }
	allowed := map[pair]int{
		{board.StatusProposed, board.StatusOpen}:          P,
		{board.StatusProposed, board.StatusCancelled}:     P,
		{board.StatusOpen, board.StatusCancelled}:         P,
		{board.StatusClaimed, board.StatusInProgress}:     P | H,
		{board.StatusClaimed, board.StatusOpen}:           P | H,
		{board.StatusClaimed, board.StatusBlocked}:        P | H,
		{board.StatusClaimed, board.StatusCancelled}:      P | H,
		{board.StatusInProgress, board.StatusNeedsReview}: P | H,
		{board.StatusInProgress, board.StatusOpen}:        P | H,
		{board.StatusInProgress, board.StatusBlocked}:     P | H,
		{board.StatusInProgress, board.StatusCancelled}:   P | H,
		{board.StatusNeedsReview, board.StatusDone}:       P,
		{board.StatusNeedsReview, board.StatusInProgress}: P,
		{board.StatusNeedsReview, board.StatusBlocked}:    P | H,
		{board.StatusNeedsReview, board.StatusCancelled}:  P | H,
		{board.StatusBlocked, board.StatusInProgress}:     P | H,
		{board.StatusBlocked, board.StatusOpen}:           P | H,
		{board.StatusBlocked, board.StatusCancelled}:      P | H,
	}
	actors := []struct {
		name string
		a    board.Actor
		bit  int
	}{{"person", person, P}, {"holder", wren, H}, {"other agent", nyx, 0}}

	checked := 0
	for _, from := range board.AllStatuses {
		for _, to := range board.AllStatuses {
			if from == to {
				continue
			}
			for _, ac := range actors {
				b, _, _ := newBoard(t, -1)
				id := reach(t, b, from)
				_, err := b.Move(ctx, ac.a, id, to, "because", 0)
				want := allowed[pair{from, to}]&ac.bit != 0
				if want && err != nil {
					t.Errorf("%s %s to %s: refused (%v), want allowed", ac.name, from, to, err)
				}
				if !want && err == nil {
					t.Errorf("%s %s to %s: allowed, want refused", ac.name, from, to)
				}
				if !want && err != nil && !errors.Is(err, board.ErrNotAllowed) && !errors.Is(err, board.ErrNotFound) {
					t.Errorf("%s %s to %s: refused with %v, want ErrNotAllowed or ErrNotFound", ac.name, from, to, err)
				}
				checked++
			}
		}
	}
	if checked != 8*7*3 {
		t.Fatalf("checked %d cases, want %d", checked, 8*7*3)
	}
}

func TestBlockedNeedsAReason(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	id := reach(t, b, board.StatusInProgress)
	_, err := b.Move(ctx, wren, id, board.StatusBlocked, " ", 0)
	wantErr(t, err, board.ErrInvalid)
}

// raceOnce has every actor claim id at the same moment through its own
// board handle, and returns each result.
func raceOnce(handles []*board.Board, actors []board.Actor, id string) []error {
	errs := make([]error, len(actors))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range actors {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = handles[i%len(handles)].Claim(ctx, actors[i], id)
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

// checkOneWinner requires exactly one success and a clean ErrAlreadyClaimed
// for everyone else. Every loser is a collision that really happened: it
// asked for a bounty someone else won in the same moment.
func checkOneWinner(t *testing.T, round int, errs []error) int {
	t.Helper()
	wins, lost := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, board.ErrAlreadyClaimed):
			lost++
		default:
			t.Fatalf("round %d: unexpected error: %v", round, err)
		}
	}
	if wins != 1 || lost != len(errs)-1 {
		t.Fatalf("round %d: %d wins, %d lost (want 1 and %d)", round, wins, lost, len(errs)-1)
	}
	return lost
}

func agents(n int) []board.Actor {
	var out []board.Actor
	for i := 0; i < n; i++ {
		out = append(out, board.AgentActor(fmt.Sprintf("agent-%d", i)))
	}
	return out
}

// Eight agents race for each of 100 bounties through one board handle.
func TestClaimRaceOneHandle(t *testing.T) {
	b, _, _ := newBoard(t, -1)
	actors := agents(8)
	collisions := 0
	for r := 0; r < 100; r++ {
		id := mustCreate(t, b, person, board.NewBounty{}).ID
		collisions += checkOneWinner(t, r, raceOnce([]*board.Board{b}, actors, id))
	}
	if collisions != 100*7 {
		t.Fatalf("%d collisions, want %d", collisions, 100*7)
	}
}

// Two board handles on one file stand in for two programs: each has its
// own write connection, so only SQLite's lock and the busy timeout keep
// them apart. The loser must never see "database is locked".
func TestClaimRaceTwoHandles(t *testing.T) {
	b1, clock, path := newBoard(t, -1)
	b2 := openAt(t, path, clock)
	handles := []*board.Board{b1, b2}
	actors := agents(4)
	for r := 0; r < 150; r++ {
		id := mustCreate(t, b1, person, board.NewBounty{}).ID
		checkOneWinner(t, r, raceOnce(handles, actors, id))
	}
}

func TestOneActiveClaimPerAgent(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	one := mustCreate(t, b, person, board.NewBounty{}).ID
	two := mustCreate(t, b, person, board.NewBounty{}).ID
	must[*board.Bounty](t)(b.Claim(ctx, wren, one))
	_, err := b.Claim(ctx, wren, two)
	wantErr(t, err, board.ErrTooManyClaims)

	// Waiting for review doesn't count as active work.
	must[*board.Bounty](t)(b.Move(ctx, wren, one, board.StatusInProgress, "", 0))
	must[*board.Bounty](t)(b.Move(ctx, wren, one, board.StatusNeedsReview, "", 0))
	must[*board.Bounty](t)(b.Claim(ctx, wren, two))
}

// One agent claims two bounties at once from two handles. With a limit of
// one, exactly one claim may succeed: the count and the claim share a
// transaction.
func TestOneActiveClaimUnderRace(t *testing.T) {
	b1, clock, path := newBoard(t, 0)
	b2 := openAt(t, path, clock)
	for r := 0; r < 100; r++ {
		ids := []string{
			mustCreate(t, b1, person, board.NewBounty{}).ID,
			mustCreate(t, b1, person, board.NewBounty{}).ID,
		}
		errs := make([]error, 2)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i, h := range []*board.Board{b1, b2} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = h.Claim(ctx, wren, ids[i])
			}()
		}
		close(start)
		wg.Wait()
		wins, limited := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				wins++
			case errors.Is(err, board.ErrTooManyClaims):
				limited++
			default:
				t.Fatalf("round %d: %v", r, err)
			}
		}
		if wins != 1 || limited != 1 {
			t.Fatalf("round %d: %d wins, %d refused (want 1 and 1)", r, wins, limited)
		}
		// Give the won bounty back so the next round starts even.
		for i, err := range errs {
			if err == nil {
				must[*board.Bounty](t)(b1.Move(ctx, wren, ids[i], board.StatusOpen, "", 0))
			}
		}
	}
}

func TestDependencies(t *testing.T) {
	b, _, _ := newBoard(t, -1)
	first := mustCreate(t, b, person, board.NewBounty{Title: "first"}).ID
	second := mustCreate(t, b, person, board.NewBounty{Title: "second", DependsOn: []string{first}})
	if len(second.DependsOn) != 1 || second.DependsOn[0] != first {
		t.Fatalf("depends_on = %v", second.DependsOn)
	}

	claimable := func() []string {
		var ids []string
		for _, bt := range must[[]*board.Bounty](t)(b.List(ctx, nyx, board.Filter{Project: "NB", Claimable: true})) {
			ids = append(ids, bt.ID)
		}
		return ids
	}
	if got := claimable(); len(got) != 1 || got[0] != first {
		t.Fatalf("claimable = %v, want only %s", got, first)
	}
	_, err := b.Claim(ctx, nyx, second.ID)
	wantErr(t, err, board.ErrDependencies)

	must[*board.Bounty](t)(b.Claim(ctx, wren, first))
	must[*board.Bounty](t)(b.Move(ctx, wren, first, board.StatusInProgress, "", 0))
	must[*board.Bounty](t)(b.Move(ctx, wren, first, board.StatusNeedsReview, "", 0))
	must[*board.Bounty](t)(b.Move(ctx, person, first, board.StatusDone, "", 0))

	if got := claimable(); len(got) != 1 || got[0] != second.ID {
		t.Fatalf("claimable = %v, want only %s", got, second.ID)
	}
	must[*board.Bounty](t)(b.Claim(ctx, nyx, second.ID))
}

func TestLeaseRenewAndLapse(t *testing.T) {
	b, clock, _ := newBoard(t, 0)
	id := mustCreate(t, b, person, board.NewBounty{}).ID
	bt := must[*board.Bounty](t)(b.Claim(ctx, wren, id))
	if want := clock.Now().Add(30 * time.Minute); !bt.LeaseExpires.Equal(want) {
		t.Fatalf("lease = %v, want %v", bt.LeaseExpires, want)
	}

	clock.Advance(29 * time.Minute)
	must[*board.Bounty](t)(b.AddNote(ctx, wren, id, "still on it"))
	clock.Advance(29 * time.Minute) // 58 minutes since the claim
	if n := must[int](t)(b.ExpireLeases(ctx)); n != 0 {
		t.Fatalf("expired %d after a renewing note, want 0", n)
	}

	clock.Advance(2 * time.Minute) // 31 since the note
	if n := must[int](t)(b.ExpireLeases(ctx)); n != 1 {
		t.Fatalf("expired %d, want 1", n)
	}
	bt, notes, err := b.Get(ctx, person, id)
	if err != nil {
		t.Fatal(err)
	}
	if bt.Status != board.StatusOpen || bt.ClaimedBy != "" || !bt.LeaseExpires.IsZero() {
		t.Fatalf("after lapse: %+v", bt)
	}
	last := notes[len(notes)-1]
	if last.Author != "noticeboard" || !strings.Contains(last.Text, "lapsed") {
		t.Fatalf("last note = %+v", last)
	}
}

// A lapsed claim must not block a new claim, even if nothing has called
// ExpireLeases yet.
func TestLapsedClaimFreedByNextWrite(t *testing.T) {
	b, clock, _ := newBoard(t, 0)
	id := mustCreate(t, b, person, board.NewBounty{}).ID
	must[*board.Bounty](t)(b.Claim(ctx, wren, id))
	clock.Advance(31 * time.Minute)
	bt := must[*board.Bounty](t)(b.Claim(ctx, nyx, id))
	if bt.ClaimedBy != "nyx" {
		t.Fatalf("held by %q, want nyx", bt.ClaimedBy)
	}
}

func TestProjectLeaseLength(t *testing.T) {
	clock := newClock()
	b := openAt(t, filepath.Join(t.TempDir(), "board.db"), clock)
	must[board.Project](t)(b.CreateProject(ctx, person, board.Project{Key: "SLOW", LeaseMinutes: 120}))
	id := mustCreate(t, b, person, board.NewBounty{Project: "SLOW"}).ID
	bt := must[*board.Bounty](t)(b.Claim(ctx, wren, id))
	if want := clock.Now().Add(2 * time.Hour); !bt.LeaseExpires.Equal(want) {
		t.Fatalf("lease = %v, want %v", bt.LeaseExpires, want)
	}
}

func TestReviewAndBlockedKeepTheirHolder(t *testing.T) {
	b, clock, _ := newBoard(t, -1)
	review := reach(t, b, board.StatusNeedsReview)
	blocked := reach(t, b, board.StatusBlocked)
	clock.Advance(5 * time.Hour)
	if n := must[int](t)(b.ExpireLeases(ctx)); n != 0 {
		t.Fatalf("expired %d, want 0", n)
	}
	for _, id := range []string{review, blocked} {
		bt, _, _ := b.Get(ctx, person, id)
		if bt.ClaimedBy != "wren" || !bt.LeaseExpires.IsZero() {
			t.Fatalf("%s: %+v", id, bt)
		}
	}
	// Resuming starts a fresh lease.
	bt := must[*board.Bounty](t)(b.Move(ctx, wren, blocked, board.StatusInProgress, "", 0))
	if want := clock.Now().Add(30 * time.Minute); !bt.LeaseExpires.Equal(want) {
		t.Fatalf("lease after resume = %v, want %v", bt.LeaseExpires, want)
	}
}

func TestNotesHolderOnly(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	id := reach(t, b, board.StatusInProgress)
	_, err := b.AddNote(ctx, nyx, id, "not mine")
	wantErr(t, err, board.ErrNotAllowed)

	before, _, _ := b.Get(ctx, person, id)
	after := must[*board.Bounty](t)(b.AddNote(ctx, person, id, "a person may note anything"))
	if after.Version != before.Version+1 {
		t.Fatalf("version %d after a note, want %d", after.Version, before.Version+1)
	}
	_, err = b.AddNote(ctx, wren, id, "   ")
	wantErr(t, err, board.ErrInvalid)
}

func TestStaleVersionRefused(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	bt := mustCreate(t, b, person, board.NewBounty{})
	old := bt.Version
	must[*board.Bounty](t)(b.AddNote(ctx, person, bt.ID, "changes the version"))
	_, err := b.Move(ctx, person, bt.ID, board.StatusCancelled, "", old)
	wantErr(t, err, board.ErrStaleVersion)
	_, err = b.Assign(ctx, person, bt.ID, "wren", old)
	wantErr(t, err, board.ErrStaleVersion)
}

func TestWhoClaimsAndAssigns(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	id := mustCreate(t, b, person, board.NewBounty{}).ID
	_, err := b.Claim(ctx, person, id)
	wantErr(t, err, board.ErrNotAllowed)
	_, err = b.Assign(ctx, wren, id, "wren", 0)
	wantErr(t, err, board.ErrNotAllowed)

	bt := must[*board.Bounty](t)(b.Assign(ctx, person, id, "nyx", 0))
	if bt.Status != board.StatusClaimed || bt.ClaimedBy != "nyx" {
		t.Fatalf("after assign: %+v", bt)
	}
	_, err = b.Claim(ctx, wren, id)
	wantErr(t, err, board.ErrAlreadyClaimed)

	proposed := reach(t, b, board.StatusProposed)
	_, err = b.Claim(ctx, wren, proposed)
	wantErr(t, err, board.ErrNotAllowed)
}

func TestSubBounties(t *testing.T) {
	b, _, _ := newBoard(t, -1)
	parent := mustCreate(t, b, person, board.NewBounty{Title: "big task"}).ID
	kid1 := mustCreate(t, b, wren, board.NewBounty{Title: "part 1", Parent: parent}).ID
	kid2 := mustCreate(t, b, wren, board.NewBounty{Title: "part 2", Parent: parent}).ID
	for _, id := range []string{kid1, kid2} {
		must[*board.Bounty](t)(b.Move(ctx, person, id, board.StatusOpen, "", 0))
	}
	must[*board.Bounty](t)(b.Claim(ctx, nyx, kid1))
	must[*board.Bounty](t)(b.Move(ctx, nyx, kid1, board.StatusInProgress, "", 0))
	must[*board.Bounty](t)(b.Move(ctx, nyx, kid1, board.StatusNeedsReview, "", 0))
	must[*board.Bounty](t)(b.Move(ctx, person, kid1, board.StatusDone, "", 0))

	bt, _, err := b.Get(ctx, person, parent)
	if err != nil {
		t.Fatal(err)
	}
	if bt.ChildrenTotal != 2 || bt.ChildrenDone != 1 {
		t.Fatalf("badge = %d/%d done, want 1/2", bt.ChildrenDone, bt.ChildrenTotal)
	}
	kids := must[[]*board.Bounty](t)(b.List(ctx, person, board.Filter{Parent: parent}))
	if len(kids) != 2 {
		t.Fatalf("%d children listed, want 2", len(kids))
	}

	// A parent in another project, or one the agent can't see, is refused.
	must[board.Project](t)(b.CreateProject(ctx, person, board.Project{Key: "OT"}))
	_, err = b.Create(ctx, person, board.NewBounty{Project: "OT", Title: "x", Parent: parent})
	wantErr(t, err, board.ErrInvalid)
	hidden := reach(t, b, board.StatusProposed) // wren's proposal
	_, err = b.Create(ctx, nyx, board.NewBounty{Project: "NB", Title: "x", Parent: hidden})
	wantErr(t, err, board.ErrInvalid)
}

func TestLabelFilterAndOrder(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	mustCreate(t, b, person, board.NewBounty{Title: "low", Priority: board.PriorityLow, Labels: []string{"ui"}})
	mustCreate(t, b, person, board.NewBounty{Title: "high", Priority: board.PriorityHigh, Labels: []string{"ui", " ui ", ""}})
	mustCreate(t, b, person, board.NewBounty{Title: "other", Labels: []string{"db"}})

	got := must[[]*board.Bounty](t)(b.List(ctx, person, board.Filter{Label: "ui"}))
	if len(got) != 2 || got[0].Title != "high" || got[1].Title != "low" {
		t.Fatalf("ui list = %v", titles(got))
	}
	if len(got[0].Labels) != 1 {
		t.Fatalf("labels not cleaned: %q", got[0].Labels)
	}
}

func titles(list []*board.Bounty) []string {
	var out []string
	for _, b := range list {
		out = append(out, b.Title)
	}
	return out
}

func TestReopenKeepsData(t *testing.T) {
	b, clock, path := newBoard(t, 0)
	mustCreate(t, b, person, board.NewBounty{Title: "survives"})
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	again := openAt(t, path, clock)
	bt, _, err := again.Get(ctx, person, "NB-1")
	if err != nil || bt.Title != "survives" {
		t.Fatalf("after reopen: %+v, %v", bt, err)
	}
	next := mustCreate(t, again, person, board.NewBounty{})
	if next.ID != "NB-2" {
		t.Fatalf("next id = %s, want NB-2", next.ID)
	}
}
