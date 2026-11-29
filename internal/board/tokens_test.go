package board_test

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

func TestTokens(t *testing.T) {
	b, _, path := newBoard(t, 0)

	tok := must[string](t)(b.IssueToken(ctx, person, "wren"))
	if !strings.HasPrefix(tok, "nb_") || len(tok) < 40 {
		t.Fatalf("token %q looks too weak", tok)
	}
	if agent := must[string](t)(b.AgentForToken(ctx, tok)); agent != "wren" {
		t.Fatalf("token belongs to %q, want wren", agent)
	}

	// One token per agent.
	_, err := b.IssueToken(ctx, person, "wren")
	wantErr(t, err, board.ErrInvalid)

	// Only a person manages tokens.
	_, err = b.IssueToken(ctx, wren, "nyx")
	wantErr(t, err, board.ErrNotAllowed)
	wantErr(t, b.RevokeToken(ctx, wren, "wren"), board.ErrNotAllowed)
	_, err = b.ListTokens(ctx, nyx)
	wantErr(t, err, board.ErrNotAllowed)

	list := must[[]board.TokenInfo](t)(b.ListTokens(ctx, person))
	if len(list) != 1 || list[0].Agent != "wren" {
		t.Fatalf("list = %+v", list)
	}

	// Wrong or malformed tokens belong to no one.
	for _, bad := range []string{"", "nb_", "nb_wrong", tok + "x", strings.TrimPrefix(tok, "nb_")} {
		if _, err := b.AgentForToken(ctx, bad); !errors.Is(err, board.ErrNotFound) {
			t.Errorf("token %q: %v, want ErrNotFound", bad, err)
		}
	}

	// The token itself is never written to disk, only its hash.
	for _, f := range []string{path, path + "-wal"} {
		data, err := os.ReadFile(f)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(tok)) {
			t.Fatalf("%s contains the token", f)
		}
	}

	// Revoking stops it at once, and frees the agent for a new token.
	if err := b.RevokeToken(ctx, person, "wren"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AgentForToken(ctx, tok); !errors.Is(err, board.ErrNotFound) {
		t.Fatalf("revoked token still works: %v", err)
	}
	wantErr(t, b.RevokeToken(ctx, person, "wren"), board.ErrNotFound)
	again := must[string](t)(b.IssueToken(ctx, person, "wren"))
	if again == tok {
		t.Fatal("new token equals the revoked one")
	}
}
