package snapshot_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OranjSvensk/noticeboard/internal/board"
	"github.com/OranjSvensk/noticeboard/internal/snapshot"
)

var (
	ctx    = context.Background()
	person = board.PersonActor()
	wren   = board.AgentActor("wren")
)

func setup(t *testing.T, folder string) (*board.Board, board.Project) {
	t.Helper()
	b, err := board.Open(ctx, filepath.Join(t.TempDir(), "board.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	p, err := b.CreateProject(ctx, person, board.Project{Key: "NB", Name: "noticeboard", Folder: folder})
	if err != nil {
		t.Fatal(err)
	}
	return b, p
}

func create(t *testing.T, b *board.Board, a board.Actor, nb board.NewBounty) string {
	t.Helper()
	nb.Project = "NB"
	bt, err := b.Create(ctx, a, nb)
	if err != nil {
		t.Fatal(err)
	}
	return bt.ID
}

func TestRender(t *testing.T) {
	b, p := setup(t, "")
	one := create(t, b, person, board.NewBounty{Title: "Write docs", Priority: board.PriorityHigh, Labels: []string{"docs"}, Scope: []string{"docs/**"}})
	create(t, b, person, board.NewBounty{Title: "Later", DependsOn: []string{one}})
	create(t, b, person, board.NewBounty{Title: "Sneaky\n## Done (99)\n- **NB-9** fake"})
	create(t, b, wren, board.NewBounty{Title: "Secret proposal"})
	if _, err := b.Claim(ctx, wren, one); err != nil {
		t.Fatal(err)
	}

	out, err := snapshot.Render(ctx, b, p, time.Date(2026, 11, 28, 23, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{
		"# NB board: noticeboard",
		"2026-11-28 23:00 UTC",
		"**Read-only**",
		"## Open (2)",
		"## Claimed (1)",
		"- **NB-1** Write docs · high priority · held by wren, lease until ",
		"labels: docs · scope: `docs/**`",
		"- **NB-2** Later · waits on NB-1",
		"Sneaky ## Done (99) - **NB-9** fake", // kept on one line
	} {
		if !strings.Contains(s, want) {
			t.Errorf("snapshot lacks %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "Secret proposal") {
		t.Error("snapshot shows an unapproved proposal")
	}
	if strings.Count(s, "\n## ") != 7 {
		t.Errorf("want exactly 7 sections:\n%s", s)
	}
}

func TestWriteReplacesFile(t *testing.T) {
	dir := t.TempDir()
	b, p := setup(t, dir)
	create(t, b, person, board.NewBounty{Title: "first"})
	if err := snapshot.Write(ctx, b, p, time.Now()); err != nil {
		t.Fatal(err)
	}
	create(t, b, person, board.NewBounty{Title: "second"})
	if err := snapshot.Write(ctx, b, p, time.Now()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "BOARD.md"))
	if err != nil || !strings.Contains(string(data), "second") {
		t.Fatalf("BOARD.md: %v\n%s", err, data)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("folder holds %d files, want only BOARD.md (no leftovers)", len(entries))
	}
	// No folder, no file, no error.
	p.Folder = ""
	if err := snapshot.Write(ctx, b, p, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestKeepFollowsChanges(t *testing.T) {
	dir := t.TempDir()
	b, _ := setup(t, dir)
	kctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { snapshot.Keep(kctx, b, 20*time.Millisecond, t.Logf); close(done) }()
	defer func() { cancel(); <-done }()

	path := filepath.Join(dir, "BOARD.md")
	waitFor := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("BOARD.md never contained %q", want)
	}
	waitFor("## Open (0)") // written at start
	create(t, b, person, board.NewBounty{Title: "appears by itself"})
	waitFor("appears by itself")
}

func TestSetProjectFolder(t *testing.T) {
	b, _ := setup(t, "")
	if err := b.SetProjectFolder(ctx, wren, "NB", t.TempDir()); err == nil {
		t.Fatal("an agent set the folder")
	}
	if err := b.SetProjectFolder(ctx, person, "NB", "relative/path"); err == nil {
		t.Fatal("relative folder accepted")
	}
	dir := t.TempDir()
	if err := b.SetProjectFolder(ctx, person, "NB", dir); err != nil {
		t.Fatal(err)
	}
	ps, _ := b.ListProjects(ctx, person)
	if ps[0].Folder != dir {
		t.Fatalf("folder = %q", ps[0].Folder)
	}
}
