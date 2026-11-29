// Package mcp is the agent endpoint: an MCP server at /mcp that turns tool
// calls into board calls. It is thin on purpose. Who the caller is comes
// only from its token; what it may do is decided by the board.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

// Options tune the endpoint. The zero value is fine.
type Options struct {
	// Version is reported to clients.
	Version string
	// SessionTimeout closes sessions idle this long. Zero means one hour.
	SessionTimeout time.Duration
	// Logf receives internal errors. Nil means the standard logger.
	Logf func(format string, args ...any)
}

const instructions = `This is a noticeboard bounty board shared by several agents.
Find work with list_bounties, claim one with claim_bounty, and start only after
the claim is confirmed. Post progress with update_bounty; each note renews your
lease. Move to needs_review when done, or release_bounty to give it back.
Propose follow-up work with propose_bounty; a person approves it.`

// NewHandler returns the agent endpoint. It answers only on /mcp, only to
// requests with a valid agent token, and refuses a non-loopback Host
// header (the SDK's DNS-rebinding guard, left on).
func NewHandler(b *board.Board, opts Options) http.Handler {
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.SessionTimeout == 0 {
		opts.SessionTimeout = time.Hour
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	t := &tools{b: b, logf: opts.Logf}

	server := sdk.NewServer(
		&sdk.Implementation{Name: "noticeboard", Version: opts.Version},
		&sdk.ServerOptions{Instructions: instructions})
	t.register(server)

	verify := func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		agent, err := b.AgentForToken(ctx, token)
		if errors.Is(err, board.ErrNotFound) {
			return nil, auth.ErrInvalidToken
		}
		if err != nil {
			// The SDK sends this error's text to the caller, so keep the
			// details in the log.
			opts.Logf("token check failed: %v", err)
			return nil, errors.New("token check failed")
		}
		// UserID is what makes the SDK refuse one agent's session id when
		// it arrives with another agent's token. It must never be empty.
		return &auth.TokenInfo{UserID: agent}, nil
	}

	handler := sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return server },
		&sdk.StreamableHTTPOptions{SessionTimeout: opts.SessionTimeout})

	mux := http.NewServeMux()
	// A pattern without a trailing slash matches /mcp exactly.
	mux.Handle("/mcp", auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{
		AllowMissingExpiration: true, // tokens last until revoked
	})(handler))
	return mux
}

// caller is the agent behind a tool call, from its verified token.
func caller(req *sdk.CallToolRequest) (board.Actor, error) {
	ti := req.Extra.TokenInfo
	if ti == nil || ti.UserID == "" {
		return board.Actor{}, errors.New("no verified identity")
	}
	return board.AgentActor(ti.UserID), nil
}

// shown are the board errors whose text is safe and useful for an agent.
var shown = []error{
	board.ErrNotFound, board.ErrInvalid, board.ErrNotAllowed,
	board.ErrAlreadyClaimed, board.ErrTooManyClaims,
	board.ErrDependencies, board.ErrStaleVersion, board.ErrScopeOverlap,
}

// toolError turns a board error into the message the agent reads. Anything
// unexpected is logged and replaced by a plain message, so database details
// never reach an agent.
func (t *tools) toolError(name string, err error) error {
	for _, e := range shown {
		if errors.Is(err, e) {
			return err
		}
	}
	t.logf("%s: %v", name, err)
	return fmt.Errorf("internal error in %s; the board logged the details", name)
}
