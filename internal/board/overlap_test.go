package board_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

func TestClaimWarnsOnOverlap(t *testing.T) {
	b, _, _ := newBoard(t, -1)
	web := mustCreate(t, b, person, board.NewBounty{Scope: []string{"internal/web/**"}}).ID
	srv := mustCreate(t, b, person, board.NewBounty{Scope: []string{"internal/web/server.go"}}).ID
	docs := mustCreate(t, b, person, board.NewBounty{Scope: []string{"docs/**"}}).ID

	first := must[*board.Bounty](t)(b.Claim(ctx, wren, web))
	if len(first.Overlaps) != 0 {
		t.Fatalf("first claim overlaps %v", first.Overlaps)
	}
	second := must[*board.Bounty](t)(b.Claim(ctx, nyx, srv))
	if strings.Join(second.Overlaps, ",") != web {
		t.Fatalf("second claim overlaps %v, want [%s]", second.Overlaps, web)
	}
	_, notes, _ := b.Get(ctx, person, srv)
	if !strings.Contains(notes[len(notes)-1].Text, "Scope overlaps "+web) {
		t.Fatalf("claim note = %q", notes[len(notes)-1].Text)
	}
	// Both sides see it now, for the card's dot.
	again, _, _ := b.Get(ctx, person, web)
	if strings.Join(again.Overlaps, ",") != srv {
		t.Fatalf("first bounty overlaps %v, want [%s]", again.Overlaps, srv)
	}
	third := must[*board.Bounty](t)(b.Claim(ctx, board.AgentActor("kit"), docs))
	if len(third.Overlaps) != 0 {
		t.Fatalf("docs claim overlaps %v", third.Overlaps)
	}

	// Once the other work is waiting for review, it no longer counts.
	must[*board.Bounty](t)(b.Move(ctx, wren, web, board.StatusInProgress, "", 0))
	must[*board.Bounty](t)(b.Move(ctx, wren, web, board.StatusNeedsReview, "", 0))
	after, _, _ := b.Get(ctx, person, srv)
	if len(after.Overlaps) != 0 {
		t.Fatalf("overlaps after review: %v", after.Overlaps)
	}
}

func TestProjectRefusesOverlap(t *testing.T) {
	clock := newClock()
	b := openAt(t, filepath.Join(t.TempDir(), "board.db"), clock)
	must[board.Project](t)(b.CreateProject(ctx, person, board.Project{Key: "ST", RefuseOverlap: true, MaxActive: -1}))
	one := mustCreate(t, b, person, board.NewBounty{Project: "ST", Scope: []string{"web/**"}}).ID
	two := mustCreate(t, b, person, board.NewBounty{Project: "ST", Scope: []string{"web/static/app.js"}}).ID
	must[*board.Bounty](t)(b.Claim(ctx, wren, one))
	_, err := b.Claim(ctx, nyx, two)
	wantErr(t, err, board.ErrScopeOverlap)
	if bt, _, _ := b.Get(ctx, person, two); bt.Status != board.StatusOpen {
		t.Fatalf("refused claim left status %s", bt.Status)
	}
	ps := must[[]board.Project](t)(b.ListProjects(ctx, person))
	if !ps[0].RefuseOverlap {
		t.Fatal("setting not stored")
	}
}
