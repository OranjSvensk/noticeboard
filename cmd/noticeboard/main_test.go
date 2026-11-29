package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckLoopback(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:8765", "[::1]:8765", "localhost:8765", "127.0.0.2:1"} {
		if err := checkLoopback(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"0.0.0.0:8765", ":8765", "[::]:8765", "192.168.1.5:8765", "example.com:8765", "8765"} {
		if err := checkLoopback(bad); err == nil {
			t.Errorf("%s allowed, want refused", bad)
		}
	}
}

// serve's flags are checked through parseServe, never by running serve,
// so a broken check fails here instead of opening a port.
func TestServeRefusesNetworkAddress(t *testing.T) {
	for _, flag := range []string{"--addr", "--ui-addr"} {
		for _, bad := range []string{"0.0.0.0:8765", ":8765", "[::]:8765"} {
			if _, err := parseServe([]string{flag, bad}); err == nil || !strings.Contains(err.Error(), "not loopback") {
				t.Errorf("serve %s %s: %v, want refused", flag, bad, err)
			}
		}
	}
	cfg, err := parseServe([]string{"--db", "x.db"})
	if err != nil || cfg.addr != "127.0.0.1:8765" || cfg.uiAddr != "127.0.0.1:8766" || cfg.db != "x.db" {
		t.Fatalf("defaults: %+v, %v", cfg, err)
	}
	if _, err := parseServe([]string{"--ui-addr", "127.0.0.1:8765"}); err == nil {
		t.Fatal("same port for agents and UI accepted")
	}
	if _, err := parseServe([]string{"extra"}); err == nil {
		t.Fatal("stray argument accepted")
	}
}

func runOut(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	err := run(args, &out)
	return out.String(), err
}

func TestProjectAndTokenCommands(t *testing.T) {
	db := filepath.Join(t.TempDir(), "sub", "board.db") // folder is created

	out, err := runOut(t, "project", "add", "NB", "noticeboard", "--db", db, "--lease-minutes", "45")
	if err != nil || !strings.Contains(out, "leases 45 minutes") {
		t.Fatalf("project add: %q, %v", out, err)
	}
	if _, err := runOut(t, "project", "add", "nb", "--db", db); err == nil {
		t.Fatal("lowercase key accepted")
	}

	out, err = runOut(t, "token", "add", "wren", "--db", db)
	if err != nil || !strings.Contains(out, "nb_") || !strings.Contains(out, "shown once") {
		t.Fatalf("token add: %q, %v", out, err)
	}
	if _, err := runOut(t, "token", "add", "wren", "--db", db); err == nil {
		t.Fatal("second token for wren accepted")
	}
	out, err = runOut(t, "token", "list", "--db", db)
	if err != nil || !strings.HasPrefix(out, "wren") || strings.Contains(out, "nb_") {
		t.Fatalf("token list: %q, %v", out, err)
	}
	if out, err = runOut(t, "token", "revoke", "wren", "--db", db); err != nil {
		t.Fatalf("token revoke: %q, %v", out, err)
	}
	if out, _ = runOut(t, "token", "list", "--db", db); !strings.Contains(out, "No tokens") {
		t.Fatalf("after revoke: %q", out)
	}

	if _, err := runOut(t, "frobnicate"); err == nil {
		t.Fatal("unknown command accepted")
	}
}

func TestFolderAndExportCommands(t *testing.T) {
	db := filepath.Join(t.TempDir(), "board.db")
	repo := t.TempDir()
	if _, err := runOut(t, "project", "add", "NB", "--db", db, "--folder", filepath.Join(repo, "missing")); err == nil {
		t.Fatal("a missing folder was accepted")
	}
	out, err := runOut(t, "project", "add", "NB", "--db", db, "--folder", repo)
	if err != nil || !strings.Contains(out, "BOARD.md") {
		t.Fatalf("project add --folder: %q, %v", out, err)
	}
	out, err = runOut(t, "export", "NB", "--db", db)
	if err != nil || !strings.HasPrefix(out, "# NB board") {
		t.Fatalf("export: %q, %v", out, err)
	}
	file := filepath.Join(t.TempDir(), "snap.md")
	if _, err := runOut(t, "export", "NB", "--db", db, "--out", file); err != nil {
		t.Fatal(err)
	}
	if _, err := runOut(t, "export", "ZZ", "--db", db); err == nil {
		t.Fatal("export of a missing project succeeded")
	}
	if out, err = runOut(t, "project", "folder", "NB", "--db", db); err != nil || !strings.Contains(out, "no longer") {
		t.Fatalf("clear folder: %q, %v", out, err)
	}
}
