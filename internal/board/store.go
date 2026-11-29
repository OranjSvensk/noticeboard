// Package board owns the truth: bounties, the state machine, and the claim
// and lease rules. It knows nothing about HTTP or MCP. The layers above it
// turn a caller's token into an Actor and call in here.
package board

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers as "sqlite"
)

// Board is an open board database.
//
// All writes go through one connection (w), so writes inside this program
// queue up instead of fighting over SQLite's lock. Each write transaction
// starts with BEGIN IMMEDIATE, which takes the write lock at once, so a
// second program on the same file also waits its turn. Reads use their
// own read-only pool (r) and never block the writer, thanks to WAL.
type Board struct {
	w, r  *sql.DB
	clock Clock

	mu   sync.Mutex
	subs map[chan struct{}]bool
}

// Subscribe returns a channel that receives a signal after every change
// this Board commits, and a function to stop. Signals coalesce: a slow
// reader gets one signal for many changes, never a backlog. Changes made
// by another program on the same file are not signalled.
func (b *Board) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	if b.subs == nil {
		b.subs = map[chan struct{}]bool{}
	}
	b.subs[ch] = true
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

func (b *Board) notify() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- struct{}{}:
		default: // a signal is already waiting
		}
	}
}

func dsn(path string, readOnly bool) string {
	d := path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	if readOnly {
		return d + "&_pragma=query_only(1)"
	}
	return d + "&_pragma=journal_mode(WAL)&_txlock=immediate"
}

// Open opens or creates the board database at path. A nil clock means the
// real one.
func Open(ctx context.Context, path string, clock Clock) (*Board, error) {
	if clock == nil {
		clock = SystemClock
	}
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetConnMaxIdleTime(0)
	if err := migrate(ctx, w); err != nil {
		w.Close()
		return nil, err
	}
	// The reader opens after the schema exists and WAL mode is set.
	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		w.Close()
		return nil, err
	}
	return &Board{w: w, r: r, clock: clock}, nil
}

// Close closes both connection pools.
func (b *Board) Close() error {
	errR := b.r.Close()
	errW := b.w.Close()
	if errW != nil {
		return errW
	}
	return errR
}

// write runs fn in one write transaction. Every write first returns lapsed
// leases to open, so a crashed agent's claim never blocks a new one.
func (b *Board) write(ctx context.Context, fn func(tx *sql.Tx, now time.Time) error) error {
	_, err := b.writeCounting(ctx, fn)
	return err
}

// writeCounting is write, also reporting how many leases it returned.
func (b *Board) writeCounting(ctx context.Context, fn func(tx *sql.Tx, now time.Time) error) (int, error) {
	tx, err := b.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() // no-op after Commit

	now := b.clock.Now()
	expired, err := expireLeases(ctx, tx, now)
	if err != nil {
		return 0, err
	}
	if fn != nil {
		if err := fn(tx, now); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	if fn != nil || expired > 0 {
		b.notify()
	}
	return expired, nil
}

// querier is what both *sql.DB and *sql.Tx offer, so read helpers work
// inside and outside a write.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
