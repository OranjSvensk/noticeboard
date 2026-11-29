package board

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Claim gives an open bounty to the calling agent (board-spec section 3).
// It is atomic: if two agents claim at once, one gets it and the other gets
// ErrAlreadyClaimed. People use Assign instead.
func (b *Board) Claim(ctx context.Context, a Actor, id string) (*Bounty, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	if a.Kind != Agent {
		return nil, fmt.Errorf("%w: only an agent claims; a person assigns", ErrNotAllowed)
	}
	return b.take(ctx, a, id, a.Name, 0)
}

// Assign gives an open bounty to an agent on a person's behalf. ifVersion,
// if not zero, must match the bounty's current version.
func (b *Board) Assign(ctx context.Context, a Actor, id, agent string, ifVersion int64) (*Bounty, error) {
	if a.Kind != Person {
		return nil, fmt.Errorf("%w: only a person assigns", ErrNotAllowed)
	}
	if err := AgentActor(agent).check(); err != nil {
		return nil, err
	}
	return b.take(ctx, a, id, agent, ifVersion)
}

// take is the shared claim: open to claimed, for agent, with every claim
// rule checked inside one write transaction.
func (b *Board) take(ctx context.Context, a Actor, id, agent string, ifVersion int64) (*Bounty, error) {
	var out *Bounty
	err := b.write(ctx, func(tx *sql.Tx, now time.Time) error {
		bt, err := loadBounty(ctx, tx, id)
		if err != nil {
			return err
		}
		if !visible(a, bt) {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		if ifVersion != 0 && bt.Version != ifVersion {
			return ErrStaleVersion
		}
		switch bt.Status {
		case StatusOpen:
		case StatusClaimed, StatusInProgress, StatusNeedsReview, StatusBlocked:
			return fmt.Errorf("%w: %s is held by %s", ErrAlreadyClaimed, id, bt.ClaimedBy)
		default:
			return fmt.Errorf("%w: %s is %s, not open", ErrNotAllowed, id, bt.Status)
		}

		var waiting int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM bounty_deps d JOIN bounties x ON x.id = d.depends_on
			 WHERE d.bounty_id = ? AND x.status <> 'done'`, id).Scan(&waiting); err != nil {
			return err
		}
		if waiting > 0 {
			return fmt.Errorf("%w: %s waits on %d other bounties", ErrDependencies, id, waiting)
		}

		p, err := loadProject(ctx, tx, bt.Project)
		if err != nil {
			return err
		}
		if p.MaxActive > 0 {
			var held int
			if err := tx.QueryRowContext(ctx,
				`SELECT count(*) FROM bounties
				 WHERE project = ? AND claimed_by = ? AND status IN ('claimed', 'in_progress')`,
				bt.Project, agent).Scan(&held); err != nil {
				return err
			}
			if held >= p.MaxActive {
				return fmt.Errorf("%w: %s holds %d in %s", ErrTooManyClaims, agent, held, bt.Project)
			}
		}

		// Scope overlap: a warning by default, a refusal if the project
		// says so (board-spec section 3).
		overlaps := []string{}
		if len(bt.Scope) > 0 {
			if overlaps, err = overlapping(ctx, tx, bt.Project, id, bt.Scope); err != nil {
				return err
			}
		}
		if len(overlaps) > 0 && p.RefuseOverlap {
			return fmt.Errorf("%w: %s overlaps %s", ErrScopeOverlap, id, strings.Join(overlaps, ", "))
		}

		// Compare-and-set: the row only changes if it is still open and
		// unchanged since we read it. The write lock already keeps other
		// writers out; this is the second guard.
		lease := now.Add(time.Duration(p.LeaseMinutes) * time.Minute)
		res, err := tx.ExecContext(ctx,
			`UPDATE bounties SET status = 'claimed', claimed_by = ?, lease_expires = ?,
			   updated_at = ?, version = version + 1
			 WHERE id = ? AND status = 'open' AND version = ?`,
			agent, toMS(lease), toMS(now), id, bt.Version)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return fmt.Errorf("%w: %s", ErrAlreadyClaimed, id)
		}

		text := "Claimed by " + agent + "."
		if a.Kind == Person {
			text = "Assigned to " + agent + "."
		}
		if len(overlaps) > 0 {
			text += " Scope overlaps " + strings.Join(overlaps, ", ") + "."
		}
		if err := addNote(ctx, tx, id, a.Name, now, text); err != nil {
			return err
		}
		out, err = loadFull(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Move changes a bounty's status, if the table in rules.go allows a to
// make that move. text is added as a note and is required for blocked.
// ifVersion, if not zero, must match the bounty's current version; the UI
// sends it so a drag based on an old view is refused.
func (b *Board) Move(ctx context.Context, a Actor, id string, to Status, text string, ifVersion int64) (*Bounty, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if len(text) > maxNote {
		return nil, fmt.Errorf("%w: note is over %d bytes", ErrInvalid, maxNote)
	}
	if to == StatusBlocked && text == "" {
		return nil, fmt.Errorf("%w: say what the bounty is blocked on", ErrInvalid)
	}
	var out *Bounty
	err := b.write(ctx, func(tx *sql.Tx, now time.Time) error {
		bt, err := loadBounty(ctx, tx, id)
		if err != nil {
			return err
		}
		if !visible(a, bt) {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		if ifVersion != 0 && bt.Version != ifVersion {
			return ErrStaleVersion
		}
		if err := allowed(a, bt, to); err != nil {
			return err
		}

		// What the move does to the holder and the lease.
		holder := any(nil)
		if bt.ClaimedBy != "" {
			holder = bt.ClaimedBy
		}
		var lease any // nil clears it
		switch {
		case to == StatusOpen:
			holder = nil // approved, or released
		case leased(to):
			p, err := loadProject(ctx, tx, bt.Project)
			if err != nil {
				return err
			}
			lease = toMS(now.Add(time.Duration(p.LeaseMinutes) * time.Minute))
		}

		res, err := tx.ExecContext(ctx,
			`UPDATE bounties SET status = ?, claimed_by = ?, lease_expires = ?,
			   updated_at = ?, version = version + 1
			 WHERE id = ? AND version = ?`,
			to, holder, lease, toMS(now), id, bt.Version)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrStaleVersion
		}

		note := fmt.Sprintf("Moved from %s to %s.", bt.Status, to)
		if text != "" {
			note += " " + text
		}
		if err := addNote(ctx, tx, id, a.Name, now, note); err != nil {
			return err
		}
		out, err = loadFull(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// AddNote appends a progress note. An agent may only note a bounty it
// holds, and its note renews the lease. A person may note any bounty.
func (b *Board) AddNote(ctx context.Context, a Actor, id, text string) (*Bounty, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return nil, fmt.Errorf("%w: note is empty", ErrInvalid)
	case len(text) > maxNote:
		return nil, fmt.Errorf("%w: note is over %d bytes", ErrInvalid, maxNote)
	}
	var out *Bounty
	err := b.write(ctx, func(tx *sql.Tx, now time.Time) error {
		bt, err := loadBounty(ctx, tx, id)
		if err != nil {
			return err
		}
		if !visible(a, bt) {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		isHolder := a.Kind == Agent && bt.ClaimedBy == a.Name &&
			(leased(bt.Status) || bt.Status == StatusNeedsReview || bt.Status == StatusBlocked)
		if a.Kind == Agent && !isHolder {
			return fmt.Errorf("%w: %s does not hold %s", ErrNotAllowed, a, id)
		}

		q := `UPDATE bounties SET updated_at = ?, version = version + 1 WHERE id = ?`
		args := []any{toMS(now), id}
		if isHolder && leased(bt.Status) {
			p, err := loadProject(ctx, tx, bt.Project)
			if err != nil {
				return err
			}
			q = `UPDATE bounties SET lease_expires = ?, updated_at = ?, version = version + 1 WHERE id = ?`
			args = append([]any{toMS(now.Add(time.Duration(p.LeaseMinutes) * time.Minute))}, args...)
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
		if err := addNote(ctx, tx, id, a.Name, now, text); err != nil {
			return err
		}
		out, err = loadFull(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ExpireLeases returns every lapsed claim to open and reports how many it
// returned. Every write already does this first; the server also calls it
// once a minute so the kanban view catches up without waiting for a write.
func (b *Board) ExpireLeases(ctx context.Context) (int, error) {
	return b.writeCounting(ctx, nil)
}

func expireLeases(ctx context.Context, tx *sql.Tx, now time.Time) (int, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, claimed_by FROM bounties
		 WHERE status IN ('claimed', 'in_progress') AND lease_expires <= ?`, toMS(now))
	if err != nil {
		return 0, err
	}
	type lapsed struct{ id, holder string }
	var found []lapsed
	for rows.Next() {
		var l lapsed
		if err := rows.Scan(&l.id, &l.holder); err != nil {
			rows.Close()
			return 0, err
		}
		found = append(found, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, l := range found {
		if _, err := tx.ExecContext(ctx,
			`UPDATE bounties SET status = 'open', claimed_by = NULL, lease_expires = NULL,
			   updated_at = ?, version = version + 1 WHERE id = ?`, toMS(now), l.id); err != nil {
			return 0, err
		}
		if err := addNote(ctx, tx, l.id, systemName, now,
			"Lease held by "+l.holder+" lapsed; back to open."); err != nil {
			return 0, err
		}
	}
	return len(found), nil
}
