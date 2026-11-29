package board_test

import (
	"testing"
	"time"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

func TestSubscribeSignalsChanges(t *testing.T) {
	b, clock, _ := newBoard(t, 0)
	ch, stop := b.Subscribe()
	defer stop()

	expect := func(want bool, what string) {
		t.Helper()
		select {
		case <-ch:
			if !want {
				t.Fatalf("%s: got a signal, want none", what)
			}
		case <-time.After(50 * time.Millisecond):
			if want {
				t.Fatalf("%s: no signal", what)
			}
		}
	}

	id := mustCreate(t, b, person, board.NewBounty{}).ID
	expect(true, "create")

	// Many changes before reading coalesce into one signal.
	must[*board.Bounty](t)(b.AddNote(ctx, person, id, "one"))
	must[*board.Bounty](t)(b.AddNote(ctx, person, id, "two"))
	expect(true, "two notes")
	expect(false, "after draining")

	// A failed write changes nothing and signals nothing.
	if _, err := b.Claim(ctx, person, id); err == nil {
		t.Fatal("person claimed")
	}
	expect(false, "failed write")

	// A sweep that finds nothing is quiet; one that frees a claim isn't.
	must[int](t)(b.ExpireLeases(ctx))
	expect(false, "empty sweep")
	must[*board.Bounty](t)(b.Claim(ctx, wren, id))
	expect(true, "claim")
	clock.Advance(31 * time.Minute)
	must[int](t)(b.ExpireLeases(ctx))
	expect(true, "sweep that freed a claim")

	stop()
	mustCreate(t, b, person, board.NewBounty{})
	expect(false, "after stop")
}

func TestPriorityFilterAndProjects(t *testing.T) {
	b, _, _ := newBoard(t, 0)
	mustCreate(t, b, person, board.NewBounty{Title: "h", Priority: board.PriorityHigh})
	mustCreate(t, b, person, board.NewBounty{Title: "l", Priority: board.PriorityLow})
	got := must[[]*board.Bounty](t)(b.List(ctx, person, board.Filter{Priorities: []board.Priority{board.PriorityHigh}}))
	if len(got) != 1 || got[0].Title != "h" {
		t.Fatalf("high only = %v", titles(got))
	}

	must[board.Project](t)(b.CreateProject(ctx, person, board.Project{Key: "AB", Name: "second"}))
	ps := must[[]board.Project](t)(b.ListProjects(ctx, nyx))
	if len(ps) != 2 || ps[0].Key != "AB" || ps[1].Key != "NB" || ps[1].LeaseMinutes != 30 {
		t.Fatalf("projects = %+v", ps)
	}
}

func TestMovesMatchesMove(t *testing.T) {
	// Every move Moves offers must succeed, for a person and for the holder.
	for _, from := range board.AllStatuses {
		for _, a := range []board.Actor{person, wren} {
			b, _, _ := newBoard(t, -1)
			id := reach(t, b, from)
			bt, _, err := b.Get(ctx, a, id)
			if err != nil {
				continue // not visible to this actor
			}
			for _, to := range board.Moves(a, bt) {
				b2, _, _ := newBoard(t, -1)
				id2 := reach(t, b2, from)
				if _, err := b2.Move(ctx, a, id2, to, "because", 0); err != nil {
					t.Errorf("%s from %s: Moves offers %s but Move says %v", a, from, to, err)
				}
			}
		}
	}
}
