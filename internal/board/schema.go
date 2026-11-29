package board

import (
	"context"
	"database/sql"
	"fmt"
)

// schemaVersion is stored in SQLite's user_version. Each later change to
// the tables adds a step to migrate and raises this number.
const schemaVersion = 4

// schemaV4 gives a project an optional folder for its BOARD.md snapshot.
var schemaV4 = []string{
	`ALTER TABLE projects ADD COLUMN folder TEXT NOT NULL DEFAULT ''`,
}

// schemaV3 lets a project refuse claims whose scope overlaps active work.
var schemaV3 = []string{
	`ALTER TABLE projects ADD COLUMN refuse_overlap INTEGER NOT NULL DEFAULT 0`,
}

// schemaV2 adds agent tokens. Only a hash of each token is stored.
var schemaV2 = []string{
	`CREATE TABLE tokens (
		agent      TEXT PRIMARY KEY,
		hash       BLOB NOT NULL UNIQUE,
		created_at INTEGER NOT NULL
	)`,
}

var schemaV1 = []string{
	`CREATE TABLE projects (
		key           TEXT PRIMARY KEY,
		name          TEXT NOT NULL,
		lease_minutes INTEGER NOT NULL CHECK (lease_minutes > 0),
		max_active    INTEGER NOT NULL,
		next_number   INTEGER NOT NULL DEFAULT 1
	)`,
	`CREATE TABLE bounties (
		id            TEXT PRIMARY KEY,
		project       TEXT NOT NULL REFERENCES projects(key),
		title         TEXT NOT NULL,
		description   TEXT NOT NULL DEFAULT '',
		status        TEXT NOT NULL CHECK (status IN ('proposed', 'open', 'claimed',
		                'in_progress', 'needs_review', 'done', 'blocked', 'cancelled')),
		priority      TEXT NOT NULL CHECK (priority IN ('low', 'normal', 'high')),
		scope         TEXT NOT NULL DEFAULT '[]',
		labels        TEXT NOT NULL DEFAULT '[]',
		parent        TEXT REFERENCES bounties(id),
		claimed_by    TEXT,
		lease_expires INTEGER,
		created_by    TEXT NOT NULL,
		created_at    INTEGER NOT NULL,
		updated_at    INTEGER NOT NULL,
		version       INTEGER NOT NULL DEFAULT 1
	)`,
	`CREATE INDEX bounties_project_status ON bounties(project, status)`,
	`CREATE INDEX bounties_holder ON bounties(claimed_by, status)`,
	`CREATE INDEX bounties_parent ON bounties(parent)`,
	`CREATE INDEX bounties_lease ON bounties(lease_expires) WHERE lease_expires IS NOT NULL`,
	`CREATE TABLE bounty_deps (
		bounty_id  TEXT NOT NULL REFERENCES bounties(id),
		depends_on TEXT NOT NULL REFERENCES bounties(id),
		PRIMARY KEY (bounty_id, depends_on)
	)`,
	`CREATE TABLE notes (
		id        INTEGER PRIMARY KEY,
		bounty_id TEXT NOT NULL REFERENCES bounties(id),
		author    TEXT NOT NULL,
		at        INTEGER NOT NULL,
		text      TEXT NOT NULL
	)`,
	`CREATE INDEX notes_bounty ON notes(bounty_id, id)`,
}

// migrate brings the database up to schemaVersion, in one transaction.
func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback()

	var v int
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	switch {
	case v == schemaVersion:
		return nil
	case v > schemaVersion:
		return fmt.Errorf("board database has schema %d; this noticeboard only knows up to %d", v, schemaVersion)
	}
	// Each step runs once, in order, from the version the file is at.
	steps := [][]string{schemaV1, schemaV2, schemaV3, schemaV4}
	for i := v; i < schemaVersion; i++ {
		for _, stmt := range steps[i] {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("schema step %d: %w", i+1, err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("set schema version: %w", err)
	}
	return tx.Commit()
}
