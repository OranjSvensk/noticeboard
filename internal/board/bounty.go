package board

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var projectKey = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,7}$`)

// CreateProject adds a board. Only a person may do this.
func (b *Board) CreateProject(ctx context.Context, a Actor, p Project) (Project, error) {
	if a.Kind != Person {
		return Project{}, fmt.Errorf("%w: only a person creates projects", ErrNotAllowed)
	}
	if !projectKey.MatchString(p.Key) {
		return Project{}, fmt.Errorf("%w: project key %q must be 1 to 8 capital letters or digits, starting with a letter", ErrInvalid, p.Key)
	}
	if err := p.normalize(); err != nil {
		return Project{}, err
	}
	err := b.write(ctx, func(tx *sql.Tx, _ time.Time) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO projects (key, name, lease_minutes, max_active, refuse_overlap, folder) VALUES (?, ?, ?, ?, ?, ?)`,
			p.Key, p.Name, p.LeaseMinutes, p.MaxActive, p.RefuseOverlap, p.Folder)
		if err != nil && strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("%w: project %s already exists", ErrInvalid, p.Key)
		}
		return err
	})
	return p, err
}

// ListProjects returns every project, by key. Agents see project keys in
// bounties anyway, so anyone may list them.
func (b *Board) ListProjects(ctx context.Context, a Actor) ([]Project, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	rows, err := b.r.QueryContext(ctx, `SELECT key, name, lease_minutes, max_active, refuse_overlap, folder FROM projects ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.Key, &p.Name, &p.LeaseMinutes, &p.MaxActive, &p.RefuseOverlap, &p.Folder); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// maxLeaseMinutes caps a project's lease at a week. A longer lease would
// let a crashed agent hold work for longer than anyone would wait.
const maxLeaseMinutes = 7 * 24 * 60

// normalize fills defaults and checks a project's settings. CreateProject
// and SetProjectSettings share it, so a setting allowed at creation is
// allowed later too, and the other way round.
func (p *Project) normalize() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		p.Name = p.Key
	}
	if len(p.Name) > 100 {
		return fmt.Errorf("%w: project name is longer than 100 characters", ErrInvalid)
	}
	if p.LeaseMinutes == 0 {
		p.LeaseMinutes = defaultLeaseMinutes
	}
	if p.LeaseMinutes < 0 || p.LeaseMinutes > maxLeaseMinutes {
		return fmt.Errorf("%w: lease minutes must be from 1 to %d (a week)", ErrInvalid, maxLeaseMinutes)
	}
	if p.MaxActive == 0 {
		p.MaxActive = defaultMaxActive
	}
	if p.MaxActive < 0 {
		p.MaxActive = -1 // any negative number means no limit; store one value
	}
	if p.Folder != "" && !filepath.IsAbs(p.Folder) {
		return fmt.Errorf("%w: folder %q must be an absolute path", ErrInvalid, p.Folder)
	}
	return nil
}

// ProjectSettings is a change to a project. A nil field stays as it is,
// so a caller can change one setting without knowing the others. The
// values mean what they mean in Project: zero lease minutes or claim limit
// is the default, a negative claim limit is no limit, an empty folder stops
// the BOARD.md snapshot.
type ProjectSettings struct {
	Name          *string
	LeaseMinutes  *int
	MaxActive     *int
	RefuseOverlap *bool
	Folder        *string
}

// SetProjectSettings changes a project's settings in one step and returns
// the project as it is now. Only a person may do this. The key can't
// change: it is part of every bounty id.
//
// A new lease length applies to the next claim or note. Claims already
// running keep the expiry they were given.
func (b *Board) SetProjectSettings(ctx context.Context, a Actor, key string, s ProjectSettings) (Project, error) {
	if a.Kind != Person {
		return Project{}, fmt.Errorf("%w: only a person changes a project's settings", ErrNotAllowed)
	}
	var p Project
	err := b.write(ctx, func(tx *sql.Tx, _ time.Time) error {
		var err error
		if p, err = loadProject(ctx, tx, key); err != nil {
			return err
		}
		if s.Name != nil {
			p.Name = *s.Name
		}
		if s.LeaseMinutes != nil {
			p.LeaseMinutes = *s.LeaseMinutes
		}
		if s.MaxActive != nil {
			p.MaxActive = *s.MaxActive
		}
		if s.RefuseOverlap != nil {
			p.RefuseOverlap = *s.RefuseOverlap
		}
		if s.Folder != nil {
			p.Folder = *s.Folder
		}
		if err := p.normalize(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE projects SET name = ?, lease_minutes = ?, max_active = ?, refuse_overlap = ?, folder = ? WHERE key = ?`,
			p.Name, p.LeaseMinutes, p.MaxActive, p.RefuseOverlap, p.Folder, key)
		return err
	})
	if err != nil {
		return Project{}, err
	}
	return p, nil
}

// SetProjectFolder sets or clears (with "") where a project's BOARD.md
// goes. Only a person may do this. The folder must be an absolute path.
func (b *Board) SetProjectFolder(ctx context.Context, a Actor, key, folder string) error {
	_, err := b.SetProjectSettings(ctx, a, key, ProjectSettings{Folder: &folder})
	return err
}

func loadProject(ctx context.Context, q querier, key string) (Project, error) {
	p := Project{Key: key}
	err := q.QueryRowContext(ctx,
		`SELECT name, lease_minutes, max_active, refuse_overlap, folder FROM projects WHERE key = ?`, key).
		Scan(&p.Name, &p.LeaseMinutes, &p.MaxActive, &p.RefuseOverlap, &p.Folder)
	if errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("%w: project %s", ErrNotFound, key)
	}
	return p, err
}

// Create adds a bounty. A person's bounty starts open; an agent's starts
// proposed and stays hidden from other agents until a person approves it.
func (b *Board) Create(ctx context.Context, a Actor, nb NewBounty) (*Bounty, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	nb.Title = strings.TrimSpace(nb.Title)
	switch {
	case nb.Title == "":
		return nil, fmt.Errorf("%w: title is empty", ErrInvalid)
	case len(nb.Title) > maxTitle:
		return nil, fmt.Errorf("%w: title is over %d bytes", ErrInvalid, maxTitle)
	case len(nb.Description) > maxDescription:
		return nil, fmt.Errorf("%w: description is over %d bytes", ErrInvalid, maxDescription)
	}
	if nb.Priority == "" {
		nb.Priority = PriorityNormal
	}
	if nb.Priority != PriorityLow && nb.Priority != PriorityNormal && nb.Priority != PriorityHigh {
		return nil, fmt.Errorf("%w: priority %q", ErrInvalid, nb.Priority)
	}
	scope, err := cleanList("scope", nb.Scope)
	if err != nil {
		return nil, err
	}
	labels, err := cleanList("labels", nb.Labels)
	if err != nil {
		return nil, err
	}
	deps, err := cleanList("depends_on", nb.DependsOn)
	if err != nil {
		return nil, err
	}

	status, createdBy := StatusOpen, personName
	if a.Kind == Agent {
		status, createdBy = StatusProposed, a.Name
	}

	var out *Bounty
	err = b.write(ctx, func(tx *sql.Tx, now time.Time) error {
		var n int64
		err := tx.QueryRowContext(ctx,
			`UPDATE projects SET next_number = next_number + 1 WHERE key = ? RETURNING next_number - 1`,
			nb.Project).Scan(&n)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: project %s", ErrNotFound, nb.Project)
		}
		if err != nil {
			return err
		}
		id := fmt.Sprintf("%s-%d", nb.Project, n)

		// Dependencies and the parent must already exist, in the same
		// project, and be visible to the caller. Because a bounty can only
		// depend on older ones, dependencies can never form a loop.
		related := deps
		if nb.Parent != "" {
			related = append(append([]string{}, deps...), nb.Parent)
		}
		for _, rid := range related {
			r, err := loadBounty(ctx, tx, rid)
			if err != nil || !visible(a, r) {
				return fmt.Errorf("%w: %s does not exist", ErrInvalid, rid)
			}
			if r.Project != nb.Project {
				return fmt.Errorf("%w: %s is in another project", ErrInvalid, rid)
			}
		}

		var parent any
		if nb.Parent != "" {
			parent = nb.Parent
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO bounties (id, project, title, description, status, priority,
			   scope, labels, parent, created_by, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, nb.Project, nb.Title, nb.Description, status, nb.Priority,
			mustJSON(scope), mustJSON(labels), parent, createdBy, toMS(now), toMS(now))
		if err != nil {
			return err
		}
		for _, d := range deps {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO bounty_deps (bounty_id, depends_on) VALUES (?, ?)`, id, d); err != nil {
				return err
			}
		}
		out, err = loadFull(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Get returns one bounty and its notes, oldest first.
func (b *Board) Get(ctx context.Context, a Actor, id string) (*Bounty, []Note, error) {
	if err := a.check(); err != nil {
		return nil, nil, err
	}
	bt, err := loadFull(ctx, b.r, id)
	if err != nil {
		return nil, nil, err
	}
	if !visible(a, bt) {
		return nil, nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	rows, err := b.r.QueryContext(ctx,
		`SELECT author, at, text FROM notes WHERE bounty_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var notes []Note
	for rows.Next() {
		var n Note
		var at int64
		if err := rows.Scan(&n.Author, &at, &n.Text); err != nil {
			return nil, nil, err
		}
		n.At = fromMS(at)
		notes = append(notes, n)
	}
	return bt, notes, rows.Err()
}

// List returns the bounties that match f and that a may see, high
// priority first, then oldest first.
func (b *Board) List(ctx context.Context, a Actor, f Filter) ([]*Bounty, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	var where []string
	var args []any
	if f.Project != "" {
		where, args = append(where, "project = ?"), append(args, f.Project)
	}
	if len(f.Statuses) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(f.Statuses)), ",")
		where = append(where, "status IN ("+marks+")")
		for _, s := range f.Statuses {
			args = append(args, s)
		}
	}
	if f.Label != "" {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(labels) WHERE value = ?)")
		args = append(args, f.Label)
	}
	if len(f.Priorities) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(f.Priorities)), ",")
		where = append(where, "priority IN ("+marks+")")
		for _, p := range f.Priorities {
			args = append(args, p)
		}
	}
	if f.ClaimedBy != "" {
		where, args = append(where, "claimed_by = ?"), append(args, f.ClaimedBy)
	}
	if f.Parent != "" {
		where, args = append(where, "parent = ?"), append(args, f.Parent)
	}
	if f.Claimable {
		where = append(where, `status = 'open' AND NOT EXISTS (
			SELECT 1 FROM bounty_deps d JOIN bounties x ON x.id = d.depends_on
			WHERE d.bounty_id = bounties.id AND x.status <> 'done')`)
	}
	if a.Kind == Agent {
		where = append(where, "(status <> 'proposed' OR created_by = ?)")
		args = append(args, a.Name)
	}
	q := `SELECT ` + bountyCols + ` FROM bounties`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += ` ORDER BY CASE priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, created_at, id`

	rows, err := b.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var list []*Bounty
	for rows.Next() {
		bt, err := scanBounty(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, bt)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, bt := range list {
		if err := fillExtras(ctx, b.r, bt); err != nil {
			return nil, err
		}
	}
	return list, nil
}

const bountyCols = `id, project, title, description, status, priority, scope, labels,
	COALESCE(parent, ''), COALESCE(claimed_by, ''), lease_expires, created_by,
	created_at, updated_at, version`

type scanner interface{ Scan(dest ...any) error }

func scanBounty(s scanner) (*Bounty, error) {
	var bt Bounty
	var scope, labels string
	var lease sql.NullInt64
	var created, updated int64
	err := s.Scan(&bt.ID, &bt.Project, &bt.Title, &bt.Description, &bt.Status,
		&bt.Priority, &scope, &labels, &bt.Parent, &bt.ClaimedBy, &lease,
		&bt.CreatedBy, &created, &updated, &bt.Version)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(scope), &bt.Scope); err != nil {
		return nil, fmt.Errorf("scope of %s: %w", bt.ID, err)
	}
	if err := json.Unmarshal([]byte(labels), &bt.Labels); err != nil {
		return nil, fmt.Errorf("labels of %s: %w", bt.ID, err)
	}
	if lease.Valid {
		bt.LeaseExpires = fromMS(lease.Int64)
	}
	bt.CreatedAt, bt.UpdatedAt = fromMS(created), fromMS(updated)
	return &bt, nil
}

// loadBounty reads the bounty row only.
func loadBounty(ctx context.Context, q querier, id string) (*Bounty, error) {
	bt, err := scanBounty(q.QueryRowContext(ctx,
		`SELECT `+bountyCols+` FROM bounties WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return bt, err
}

// loadFull reads the row plus dependencies and child counts.
func loadFull(ctx context.Context, q querier, id string) (*Bounty, error) {
	bt, err := loadBounty(ctx, q, id)
	if err != nil {
		return nil, err
	}
	return bt, fillExtras(ctx, q, bt)
}

func fillExtras(ctx context.Context, q querier, bt *Bounty) error {
	rows, err := q.QueryContext(ctx,
		`SELECT depends_on FROM bounty_deps WHERE bounty_id = ? ORDER BY depends_on`, bt.ID)
	if err != nil {
		return err
	}
	bt.DependsOn = []string{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			rows.Close()
			return err
		}
		bt.DependsOn = append(bt.DependsOn, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := q.QueryRowContext(ctx,
		`SELECT count(*), COALESCE(SUM(status = 'done'), 0) FROM bounties WHERE parent = ?`, bt.ID).
		Scan(&bt.ChildrenTotal, &bt.ChildrenDone); err != nil {
		return err
	}
	bt.Overlaps = []string{}
	if leased(bt.Status) && len(bt.Scope) > 0 {
		var err error
		bt.Overlaps, err = overlapping(ctx, q, bt.Project, bt.ID, bt.Scope)
		return err
	}
	return nil
}

// overlapping lists the active bounties in project, other than id, whose
// scope overlaps scope.
func overlapping(ctx context.Context, q querier, project, id string, scope []string) ([]string, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, scope FROM bounties
		 WHERE project = ? AND id <> ? AND status IN ('claimed', 'in_progress') AND scope <> '[]'
		 ORDER BY id`, project, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var other, raw string
		if err := rows.Scan(&other, &raw); err != nil {
			return nil, err
		}
		var otherScope []string
		if err := json.Unmarshal([]byte(raw), &otherScope); err != nil {
			return nil, fmt.Errorf("scope of %s: %w", other, err)
		}
		if scopesOverlap(scope, otherScope) {
			out = append(out, other)
		}
	}
	return out, rows.Err()
}

// cleanList trims entries, drops empty ones and duplicates, and caps the
// count.
func cleanList(field string, in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		if len(s) > maxTitle {
			return nil, fmt.Errorf("%w: an entry in %s is over %d bytes", ErrInvalid, field, maxTitle)
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) > maxListItems {
		return nil, fmt.Errorf("%w: %s has over %d entries", ErrInvalid, field, maxListItems)
	}
	return out, nil
}

func mustJSON(v []string) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // a []string always marshals
	}
	return string(data)
}

func addNote(ctx context.Context, tx *sql.Tx, id, author string, now time.Time, text string) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO notes (bounty_id, author, at, text) VALUES (?, ?, ?, ?)`,
		id, author, toMS(now), text)
	return err
}
