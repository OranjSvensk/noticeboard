// Package claim is a throwaway spike: can two clients claim the same bounty
// at the same moment, with exactly one winning, on SQLite?
package claim

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers as "sqlite"
)

var (
	ErrAlreadyClaimed = errors.New("already claimed")
	ErrTooManyClaims  = errors.New("agent already holds its limit of claims")
	ErrNoSuchBounty   = errors.New("no such bounty")
)

// Open opens the board file with the settings the real board would use:
// WAL so readers don't block the writer, a busy timeout so a second writer
// waits instead of failing, and IMMEDIATE transactions so a claim takes the
// write lock at BEGIN rather than halfway through.
func Open(path string) (*sql.DB, error) {
	dsn := path +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(1)" +
		"&_txlock=immediate"
	return sql.Open("sqlite", dsn)
}

const schema = `
CREATE TABLE IF NOT EXISTS bounties (
	id            TEXT PRIMARY KEY,
	status        TEXT NOT NULL DEFAULT 'open',
	claimed_by    TEXT,
	lease_expires INTEGER,
	version       INTEGER NOT NULL DEFAULT 1
);`

func Init(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, schema)
	return err
}

func AddOpen(ctx context.Context, db *sql.DB, id string) error {
	_, err := db.ExecContext(ctx,
		`INSERT INTO bounties (id) VALUES (?)
		 ON CONFLICT(id) DO UPDATE SET status='open', claimed_by=NULL,
		   lease_expires=NULL, version=version+1`, id)
	return err
}

// Claim tries to give bounty id to agent. maxActive is the per-agent limit
// of claims held at once; 0 means no limit.
//
// The limit check and the claim run in one IMMEDIATE transaction, so two
// claims by the same agent can't both pass the check. The claim itself is a
// compare-and-set: it only changes the row if the status is still 'open',
// and RowsAffected says whether this call was the one that changed it.
func Claim(ctx context.Context, db *sql.DB, id, agent string, leaseUntil int64, maxActive int) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() // no-op after Commit

	if maxActive > 0 {
		var held int
		err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM bounties
			 WHERE claimed_by = ? AND status IN ('claimed', 'in_progress')`,
			agent).Scan(&held)
		if err != nil {
			return fmt.Errorf("count claims: %w", err)
		}
		if held >= maxActive {
			return ErrTooManyClaims
		}
	}

	res, err := tx.ExecContext(ctx,
		`UPDATE bounties
		 SET status = 'claimed', claimed_by = ?, lease_expires = ?, version = version + 1
		 WHERE id = ? AND status = 'open'`,
		agent, leaseUntil, id)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		var exists int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM bounties WHERE id = ?`, id).Scan(&exists); err != nil {
			return fmt.Errorf("check exists: %w", err)
		}
		if exists == 0 {
			return ErrNoSuchBounty
		}
		return ErrAlreadyClaimed
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
