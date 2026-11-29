package board

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
)

// tokenPrefix marks noticeboard tokens, so secret scanners and people can
// tell what a leaked string is.
const tokenPrefix = "nb_"

// TokenInfo describes an issued token. The token itself is never stored,
// so it can't be shown again.
type TokenInfo struct {
	Agent     string
	CreatedAt time.Time
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// IssueToken makes a new token for agent and returns it. This is the only
// time the token is visible. An agent has at most one token; revoke the
// old one first to replace it. Only a person may issue tokens.
func (b *Board) IssueToken(ctx context.Context, a Actor, agent string) (string, error) {
	if a.Kind != Person {
		return "", fmt.Errorf("%w: only a person issues tokens", ErrNotAllowed)
	}
	if err := AgentActor(agent).check(); err != nil {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)

	err := b.write(ctx, func(tx *sql.Tx, now time.Time) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO tokens (agent, hash, created_at) VALUES (?, ?, ?)`,
			agent, hashToken(token), toMS(now))
		if err != nil && strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("%w: %s already has a token; revoke it first", ErrInvalid, agent)
		}
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// RevokeToken removes agent's token. It stops working on the next request.
func (b *Board) RevokeToken(ctx context.Context, a Actor, agent string) error {
	if a.Kind != Person {
		return fmt.Errorf("%w: only a person revokes tokens", ErrNotAllowed)
	}
	return b.write(ctx, func(tx *sql.Tx, _ time.Time) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM tokens WHERE agent = ?`, agent)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fmt.Errorf("%w: no token for %s", ErrNotFound, agent)
		}
		return nil
	})
}

// ListTokens lists which agents have a token. Only a person may list them.
func (b *Board) ListTokens(ctx context.Context, a Actor) ([]TokenInfo, error) {
	if a.Kind != Person {
		return nil, fmt.Errorf("%w: only a person lists tokens", ErrNotAllowed)
	}
	rows, err := b.r.QueryContext(ctx, `SELECT agent, created_at FROM tokens ORDER BY agent`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TokenInfo
	for rows.Next() {
		var t TokenInfo
		var at int64
		if err := rows.Scan(&t.Agent, &at); err != nil {
			return nil, err
		}
		t.CreatedAt = fromMS(at)
		out = append(out, t)
	}
	return out, rows.Err()
}

// AgentForToken says which agent a token belongs to, or ErrNotFound. The
// agent endpoint calls it on every request, so a revoked token is refused
// at once. Tokens are long and random, so looking up their hash leaks
// nothing useful through timing.
func (b *Board) AgentForToken(ctx context.Context, token string) (string, error) {
	if !strings.HasPrefix(token, tokenPrefix) || len(token) > 200 {
		return "", ErrNotFound
	}
	var agent string
	err := b.r.QueryRowContext(ctx,
		`SELECT agent FROM tokens WHERE hash = ?`, hashToken(token)).Scan(&agent)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return agent, err
}
