package board

import (
	"errors"
	"fmt"
	"time"
)

// Status is where a bounty is in its lifecycle (board-spec section 2).
type Status string

const (
	StatusProposed    Status = "proposed"
	StatusOpen        Status = "open"
	StatusClaimed     Status = "claimed"
	StatusInProgress  Status = "in_progress"
	StatusNeedsReview Status = "needs_review"
	StatusDone        Status = "done"
	StatusBlocked     Status = "blocked"
	StatusCancelled   Status = "cancelled"
)

// AllStatuses lists every status in kanban column order.
var AllStatuses = []Status{
	StatusProposed, StatusOpen, StatusClaimed, StatusInProgress,
	StatusNeedsReview, StatusDone, StatusBlocked, StatusCancelled,
}

// Priority is low, normal or high.
type Priority string

const (
	PriorityLow    Priority = "low"
	PriorityNormal Priority = "normal"
	PriorityHigh   Priority = "high"
)

// ActorKind says whether a call comes from a person (the UI side) or an
// agent (the MCP side).
type ActorKind int

const (
	Person ActorKind = iota + 1
	Agent
)

// personName is how a person appears in created_by and notes.
const personName = "human"

// systemName is the author of notes the board writes itself.
const systemName = "noticeboard"

// Actor is who is making a call. The layer above the board builds it from
// the caller's token, never from anything the caller says about itself.
type Actor struct {
	Kind ActorKind
	Name string
}

// PersonActor is the person at the UI.
func PersonActor() Actor { return Actor{Kind: Person, Name: personName} }

// AgentActor is the agent a token belongs to.
func AgentActor(name string) Actor { return Actor{Kind: Agent, Name: name} }

func (a Actor) String() string {
	if a.Kind == Person {
		return personName
	}
	return "agent " + a.Name
}

func (a Actor) check() error {
	switch a.Kind {
	case Person:
		return nil
	case Agent:
		if a.Name == "" || len(a.Name) > 64 || a.Name == personName || a.Name == systemName {
			return fmt.Errorf("%w: bad agent name %q", ErrInvalid, a.Name)
		}
		return nil
	}
	return fmt.Errorf("%w: unknown actor", ErrInvalid)
}

// Project is one board. Key is the short prefix of its bounty ids, as in
// NB-12.
type Project struct {
	Key  string
	Name string
	// LeaseMinutes is how long a claim lasts without a progress note.
	// Zero means the default, 30.
	LeaseMinutes int
	// MaxActive is how many claimed or in-progress bounties one agent may
	// hold in this project at once. Zero means the default, 1. A negative
	// number means no limit.
	MaxActive int
	// RefuseOverlap turns the scope-overlap warning into a refusal: a claim
	// whose scope overlaps another active claim fails.
	RefuseOverlap bool
	// Folder, if set, is where the BOARD.md snapshot is written, usually
	// the project's repo. Empty means no snapshot file.
	Folder string
}

const (
	defaultLeaseMinutes = 30
	defaultMaxActive    = 1
)

// Bounty is one task on the board (board-spec section 1).
type Bounty struct {
	ID          string
	Project     string
	Title       string
	Description string
	Status      Status
	Priority    Priority
	Scope       []string
	Labels      []string
	DependsOn   []string
	Parent      string
	ClaimedBy   string
	// LeaseExpires is zero when the bounty has no lease.
	LeaseExpires time.Time
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	// Version goes up on every change, notes included.
	Version int64
	// ChildrenTotal and ChildrenDone count the bounties whose Parent is
	// this one, for the "2/3 done" badge.
	ChildrenTotal int
	ChildrenDone  int
	// Overlaps lists the other active (claimed or in-progress) bounties in
	// this project whose scope could touch the same files. It is filled
	// only while this bounty is active itself.
	Overlaps []string
}

// Note is one entry in a bounty's append-only log.
type Note struct {
	Author string
	At     time.Time
	Text   string
}

// NewBounty is what a caller supplies to create a bounty.
type NewBounty struct {
	Project     string
	Title       string
	Description string
	Priority    Priority // empty means normal
	Scope       []string
	Labels      []string
	DependsOn   []string
	Parent      string
}

// Filter narrows List. Empty fields match everything.
type Filter struct {
	Project    string
	Statuses   []Status
	Label      string
	Priorities []Priority
	ClaimedBy  string
	Parent     string
	// Claimable keeps only open bounties whose dependencies are all done.
	Claimable bool
}

// Errors a caller can test for with errors.Is.
var (
	ErrNotFound       = errors.New("not found")
	ErrInvalid        = errors.New("invalid input")
	ErrNotAllowed     = errors.New("not allowed")
	ErrAlreadyClaimed = errors.New("already claimed")
	ErrTooManyClaims  = errors.New("agent already holds its limit of claims")
	ErrDependencies   = errors.New("dependencies not done")
	ErrStaleVersion   = errors.New("bounty changed since it was read")
	ErrScopeOverlap   = errors.New("scope overlaps active work")
)

// Length limits, so one caller can't fill the database with one field.
const (
	maxTitle       = 200
	maxDescription = 20000
	maxNote        = 10000
	maxListItems   = 50
)
