package board

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// A database made by schema 1 opens, gains the tokens table, and keeps its
// data. A database from a newer noticeboard is refused, not damaged.
func TestMigrateFromV1(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "board.db")

	old, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range append(append([]string{}, schemaV1...),
		`INSERT INTO projects (key, name, lease_minutes, max_active) VALUES ('NB', 'nb', 30, 1)`,
		`PRAGMA user_version = 1`) {
		if _, err := old.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()

	b, err := Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loadProject(ctx, b.r, "NB"); err != nil {
		t.Fatalf("project lost in migration: %v", err)
	}
	if _, err := b.IssueToken(ctx, PersonActor(), "wren"); err != nil {
		t.Fatalf("tokens table missing after migration: %v", err)
	}
	var v int
	if err := b.r.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil || v != schemaVersion {
		t.Fatalf("user_version = %d (%v), want %d", v, err, schemaVersion)
	}
	if _, err := b.w.ExecContext(ctx, `PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	b.Close()

	if b, err := Open(ctx, path, nil); err == nil {
		b.Close()
		t.Fatal("opened a database from a newer schema")
	}
}
