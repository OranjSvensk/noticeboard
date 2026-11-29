// Package snapshot writes BOARD.md: a read-only Markdown view of one
// project's board, for tools and models that can read files but can't
// speak MCP. It is never read back; the database is the only truth.
package snapshot

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

// FileName is the snapshot's name inside a project's folder.
const FileName = "BOARD.md"

// order is how sections appear: work someone can pick up first.
var order = []struct {
	status board.Status
	title  string
}{
	{board.StatusOpen, "Open"},
	{board.StatusClaimed, "Claimed"},
	{board.StatusInProgress, "In progress"},
	{board.StatusBlocked, "Blocked"},
	{board.StatusNeedsReview, "Needs review"},
	{board.StatusDone, "Done"},
	{board.StatusCancelled, "Cancelled"},
}

// Render builds BOARD.md for project p. It shows what an agent may see:
// proposals waiting for approval are left out.
func Render(ctx context.Context, b *board.Board, p board.Project, now time.Time) ([]byte, error) {
	// An agent's view: the board hides other agents' proposals from it.
	viewer := board.AgentActor("snapshot")
	list, err := b.List(ctx, viewer, board.Filter{Project: p.Key})
	if err != nil {
		return nil, err
	}
	by := map[board.Status][]*board.Bounty{}
	for _, bt := range list {
		if bt.Status == board.StatusProposed {
			continue
		}
		by[bt.Status] = append(by[bt.Status], bt)
	}

	var w bytes.Buffer
	fmt.Fprintf(&w, "# %s board: %s\n\n", p.Key, oneLine(p.Name))
	fmt.Fprintf(&w, "Snapshot written by noticeboard at %s. **Read-only**: edits here are overwritten. "+
		"To claim or update work, use the board's MCP tools.\n", now.UTC().Format("2006-01-02 15:04 UTC"))
	for _, sec := range order {
		items := by[sec.status]
		fmt.Fprintf(&w, "\n## %s (%d)\n\n", sec.title, len(items))
		if len(items) == 0 {
			w.WriteString("None.\n")
			continue
		}
		short := sec.status == board.StatusDone || sec.status == board.StatusCancelled
		for _, bt := range items {
			fmt.Fprintf(&w, "- **%s** %s", bt.ID, oneLine(bt.Title))
			if !short {
				w.WriteString(details(bt))
			}
			w.WriteString("\n")
		}
	}
	return w.Bytes(), nil
}

func details(bt *board.Bounty) string {
	var parts []string
	if bt.Priority != board.PriorityNormal {
		parts = append(parts, string(bt.Priority)+" priority")
	}
	if bt.ClaimedBy != "" {
		held := "held by " + bt.ClaimedBy
		if !bt.LeaseExpires.IsZero() {
			held += ", lease until " + bt.LeaseExpires.UTC().Format("15:04 UTC")
		}
		parts = append(parts, held)
	}
	if len(bt.DependsOn) > 0 {
		parts = append(parts, "waits on "+strings.Join(bt.DependsOn, ", "))
	}
	if bt.Parent != "" {
		parts = append(parts, "part of "+bt.Parent)
	}
	if bt.ChildrenTotal > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d sub-bounties done", bt.ChildrenDone, bt.ChildrenTotal))
	}
	if len(bt.Labels) > 0 {
		parts = append(parts, "labels: "+oneLine(strings.Join(bt.Labels, ", ")))
	}
	if len(bt.Scope) > 0 {
		parts = append(parts, "scope: `"+strings.ReplaceAll(oneLine(strings.Join(bt.Scope, "`, `")), "\n", " ")+"`")
	}
	if len(bt.Overlaps) > 0 {
		parts = append(parts, "scope overlaps "+strings.Join(bt.Overlaps, ", "))
	}
	if len(parts) == 0 {
		return ""
	}
	return " · " + strings.Join(parts, " · ")
}

// oneLine keeps agent-written text on one line, so it can't start new
// sections or list items of its own.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// Write renders p's snapshot into its folder, replacing the file in one
// step (write a temporary file, then rename) so a reader never sees half a
// file. A project without a folder is skipped.
func Write(ctx context.Context, b *board.Board, p board.Project, now time.Time) error {
	if p.Folder == "" {
		return nil
	}
	data, err := Render(ctx, b, p, now)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(p.Folder, ".BOARD-*.md.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone after a successful rename anyway
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// On Windows, replacing a file fails while another program has it
	// open (an editor, or an agent reading it). That passes quickly, so
	// try a few times before giving up.
	dst := filepath.Join(p.Folder, FileName)
	for attempt := 1; ; attempt++ {
		err = os.Rename(tmp.Name(), dst)
		if err == nil || attempt == 8 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt*25) * time.Millisecond):
		}
	}
}

// Keep rewrites every project's snapshot after board changes until ctx
// ends. Bursts of changes are gathered for a short delay and written once.
func Keep(ctx context.Context, b *board.Board, delay time.Duration, logf func(string, ...any)) {
	if logf == nil {
		logf = log.Printf
	}
	changes, stop := b.Subscribe()
	defer stop()
	// writeAll reports whether every snapshot was written.
	writeAll := func() bool {
		projects, err := b.ListProjects(ctx, board.PersonActor())
		if err != nil {
			if ctx.Err() == nil {
				logf("snapshot: %v", err)
			}
			return false
		}
		ok := true
		for _, p := range projects {
			if err := Write(ctx, b, p, time.Now()); err != nil && ctx.Err() == nil {
				logf("snapshot %s: %v", p.Key, err)
				ok = false
			}
		}
		return ok
	}
	ok := writeAll() // once at start, so the file is fresh even before a change
	for {
		// After a failed write, try again in a second even if nothing
		// changes, so BOARD.md doesn't stay stale.
		var retry <-chan time.Time
		if !ok {
			retry = time.After(time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-changes:
		case <-retry:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		// Drain a signal that came during the delay; this write covers it.
		select {
		case <-changes:
		default:
		}
		ok = writeAll()
	}
}
