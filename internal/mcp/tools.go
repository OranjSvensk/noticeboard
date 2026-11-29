package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/OranjSvensk/noticeboard/internal/board"
)

type tools struct {
	b    *board.Board
	logf func(format string, args ...any)
}

// Views are what agents see. They are separate from the board's types so
// the wire format stays stable when the board changes inside.

type bountyView struct {
	ID            string   `json:"id"`
	Project       string   `json:"project"`
	Title         string   `json:"title"`
	Description   string   `json:"description,omitempty"`
	Status        string   `json:"status"`
	Priority      string   `json:"priority"`
	Scope         []string `json:"scope"`
	Labels        []string `json:"labels"`
	DependsOn     []string `json:"depends_on"`
	Parent        string   `json:"parent,omitempty"`
	ClaimedBy     string   `json:"claimed_by,omitempty"`
	LeaseExpires  string   `json:"lease_expires,omitempty" jsonschema:"when the claim lapses unless a note renews it (RFC 3339)"`
	CreatedBy     string   `json:"created_by"`
	Version       int64    `json:"version"`
	ChildrenTotal int      `json:"children_total,omitempty"`
	ChildrenDone  int      `json:"children_done,omitempty"`
	Overlaps      []string `json:"overlaps,omitempty" jsonschema:"other active bounties whose scope could touch the same files"`
}

type noteView struct {
	Author string `json:"author"`
	At     string `json:"at"`
	Text   string `json:"text"`
}

func view(b *board.Bounty) bountyView {
	v := bountyView{
		ID: b.ID, Project: b.Project, Title: b.Title, Description: b.Description,
		Status: string(b.Status), Priority: string(b.Priority),
		Scope: nonNil(b.Scope), Labels: nonNil(b.Labels), DependsOn: nonNil(b.DependsOn),
		Parent: b.Parent, ClaimedBy: b.ClaimedBy, CreatedBy: b.CreatedBy, Version: b.Version,
		ChildrenTotal: b.ChildrenTotal, ChildrenDone: b.ChildrenDone,
		Overlaps: b.Overlaps,
	}
	if !b.LeaseExpires.IsZero() {
		v.LeaseExpires = b.LeaseExpires.UTC().Format(time.RFC3339)
	}
	return v
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Inputs. Fields marked omitempty are optional.

type noInput struct{}

type idInput struct {
	ID string `json:"id" jsonschema:"bounty id, for example NB-12"`
}

type listInput struct {
	Project   string   `json:"project,omitempty" jsonschema:"project key, for example NB"`
	Status    []string `json:"status,omitempty" jsonschema:"only these statuses"`
	Label     string   `json:"label,omitempty"`
	ClaimedBy string   `json:"claimed_by,omitempty" jsonschema:"only bounties held by this agent"`
	All       bool     `json:"all,omitempty" jsonschema:"list every status; without this and without status, only open bounties you can claim now are listed"`
}

type updateInput struct {
	ID     string `json:"id" jsonschema:"bounty id"`
	Note   string `json:"note,omitempty" jsonschema:"progress note; renews your lease"`
	MoveTo string `json:"move_to,omitempty" jsonschema:"optional: in_progress, needs_review or blocked (blocked needs a note saying why)"`
}

type releaseInput struct {
	ID   string `json:"id" jsonschema:"bounty id"`
	Note string `json:"note,omitempty" jsonschema:"why you are giving it back"`
}

type proposeInput struct {
	Project     string   `json:"project" jsonschema:"project key"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty" jsonschema:"what needs doing and what done looks like"`
	Priority    string   `json:"priority,omitempty" jsonschema:"low, normal or high"`
	Scope       []string `json:"scope,omitempty" jsonschema:"file globs or areas it touches"`
	Labels      []string `json:"labels,omitempty"`
	DependsOn   []string `json:"depends_on,omitempty" jsonschema:"bounty ids that must be done first"`
	Parent      string   `json:"parent,omitempty" jsonschema:"the bounty this one splits off from"`
}

// Outputs.

type whoamiOutput struct {
	Agent string `json:"agent" jsonschema:"the agent name the board knows you by"`
}

type listOutput struct {
	Bounties []bountyView `json:"bounties"`
}

type getOutput struct {
	Bounty bountyView `json:"bounty"`
	Notes  []noteView `json:"notes"`
}

type bountyOutput struct {
	Bounty bountyView `json:"bounty"`
	// Warning is set when a claim succeeded but deserves a second look.
	Warning string `json:"warning,omitempty"`
}

func (t *tools) register(s *sdk.Server) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "whoami",
		Description: "Says which agent the board knows you as. Takes no input.",
	}, t.whoami)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "list_bounties",
		Description: "Lists bounties. By default only open ones you can claim now, high priority first.",
	}, t.list)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "get_bounty",
		Description: "Shows one bounty with its notes.",
	}, t.get)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "claim_bounty",
		Description: "Claims an open bounty. Start work only after this succeeds. Returns the lease expiry.",
	}, t.claim)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "update_bounty",
		Description: "Adds a progress note to a bounty you hold and renews its lease, optionally moving it to in_progress, needs_review or blocked.",
	}, t.update)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "release_bounty",
		Description: "Gives a bounty you hold back to open.",
	}, t.release)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "propose_bounty",
		Description: "Proposes a new bounty, for example a follow-up you found. A person approves it before others see it.",
	}, t.propose)
}

func (t *tools) whoami(_ context.Context, req *sdk.CallToolRequest, _ noInput) (*sdk.CallToolResult, whoamiOutput, error) {
	a, err := caller(req)
	if err != nil {
		return nil, whoamiOutput{}, err
	}
	return nil, whoamiOutput{Agent: a.Name}, nil
}

func (t *tools) list(ctx context.Context, req *sdk.CallToolRequest, in listInput) (*sdk.CallToolResult, listOutput, error) {
	a, err := caller(req)
	if err != nil {
		return nil, listOutput{}, err
	}
	f := board.Filter{Project: in.Project, Label: in.Label, ClaimedBy: in.ClaimedBy}
	for _, s := range in.Status {
		f.Statuses = append(f.Statuses, board.Status(s))
	}
	f.Claimable = len(f.Statuses) == 0 && !in.All
	list, err := t.b.List(ctx, a, f)
	if err != nil {
		return nil, listOutput{}, t.toolError("list_bounties", err)
	}
	out := listOutput{Bounties: []bountyView{}}
	for _, b := range list {
		out.Bounties = append(out.Bounties, view(b))
	}
	return nil, out, nil
}

func (t *tools) get(ctx context.Context, req *sdk.CallToolRequest, in idInput) (*sdk.CallToolResult, getOutput, error) {
	a, err := caller(req)
	if err != nil {
		return nil, getOutput{}, err
	}
	b, notes, err := t.b.Get(ctx, a, in.ID)
	if err != nil {
		return nil, getOutput{}, t.toolError("get_bounty", err)
	}
	out := getOutput{Bounty: view(b), Notes: []noteView{}}
	for _, n := range notes {
		out.Notes = append(out.Notes, noteView{Author: n.Author, At: n.At.UTC().Format(time.RFC3339), Text: n.Text})
	}
	return nil, out, nil
}

func (t *tools) claim(ctx context.Context, req *sdk.CallToolRequest, in idInput) (*sdk.CallToolResult, bountyOutput, error) {
	a, err := caller(req)
	if err != nil {
		return nil, bountyOutput{}, err
	}
	b, err := t.b.Claim(ctx, a, in.ID)
	if err != nil {
		return nil, bountyOutput{}, t.toolError("claim_bounty", err)
	}
	out := bountyOutput{Bounty: view(b)}
	if len(b.Overlaps) > 0 {
		out.Warning = "Claimed, but its scope overlaps " + strings.Join(b.Overlaps, ", ") +
			", which another agent is working on. Check with get_bounty before editing the same files."
	}
	return nil, out, nil
}

// agentMoves are the only targets update_bounty accepts. Everything else
// an agent may do has its own tool, or is a person's move.
var agentMoves = map[string]board.Status{
	"in_progress":  board.StatusInProgress,
	"needs_review": board.StatusNeedsReview,
	"blocked":      board.StatusBlocked,
}

func (t *tools) update(ctx context.Context, req *sdk.CallToolRequest, in updateInput) (*sdk.CallToolResult, bountyOutput, error) {
	a, err := caller(req)
	if err != nil {
		return nil, bountyOutput{}, err
	}
	var b *board.Bounty
	switch {
	case in.MoveTo != "":
		to, ok := agentMoves[in.MoveTo]
		if !ok {
			return nil, bountyOutput{}, fmt.Errorf("%w: move_to must be in_progress, needs_review or blocked", board.ErrInvalid)
		}
		// The note and the move are one change on the board.
		b, err = t.b.Move(ctx, a, in.ID, to, in.Note, 0)
	case in.Note != "":
		b, err = t.b.AddNote(ctx, a, in.ID, in.Note)
	default:
		return nil, bountyOutput{}, errors.New("give a note, a move_to, or both")
	}
	if err != nil {
		return nil, bountyOutput{}, t.toolError("update_bounty", err)
	}
	return nil, bountyOutput{Bounty: view(b)}, nil
}

func (t *tools) release(ctx context.Context, req *sdk.CallToolRequest, in releaseInput) (*sdk.CallToolResult, bountyOutput, error) {
	a, err := caller(req)
	if err != nil {
		return nil, bountyOutput{}, err
	}
	b, err := t.b.Move(ctx, a, in.ID, board.StatusOpen, in.Note, 0)
	if err != nil {
		return nil, bountyOutput{}, t.toolError("release_bounty", err)
	}
	return nil, bountyOutput{Bounty: view(b)}, nil
}

func (t *tools) propose(ctx context.Context, req *sdk.CallToolRequest, in proposeInput) (*sdk.CallToolResult, bountyOutput, error) {
	a, err := caller(req)
	if err != nil {
		return nil, bountyOutput{}, err
	}
	b, err := t.b.Create(ctx, a, board.NewBounty{
		Project: in.Project, Title: in.Title, Description: in.Description,
		Priority: board.Priority(in.Priority), Scope: in.Scope, Labels: in.Labels,
		DependsOn: in.DependsOn, Parent: in.Parent,
	})
	if err != nil {
		return nil, bountyOutput{}, t.toolError("propose_bounty", err)
	}
	return nil, bountyOutput{Bounty: view(b)}, nil
}
