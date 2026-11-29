package board

import "fmt"

// who says which callers may make a move.
type who uint8

const (
	byHolder who = 1 << iota // the agent holding the bounty
	byPerson                 // the person at the UI
)

type move struct{ from, to Status }

// moves is the "who may do what" table from board-spec section 2, as data.
// A move that isn't listed is never allowed. Claiming (open to claimed) is
// not here: it goes through Claim and Assign, which add the claim rules.
//
// Two moves fill gaps the spec leaves: leaving blocked (back to
// in_progress) and a person sending work back from needs_review to
// in_progress.
var moves = map[move]who{
	{StatusProposed, StatusOpen}:      byPerson, // approve
	{StatusProposed, StatusCancelled}: byPerson,
	{StatusOpen, StatusCancelled}:     byPerson,

	{StatusClaimed, StatusInProgress}: byHolder | byPerson,
	{StatusClaimed, StatusOpen}:       byHolder | byPerson, // release
	{StatusClaimed, StatusBlocked}:    byHolder | byPerson,
	{StatusClaimed, StatusCancelled}:  byHolder | byPerson,

	{StatusInProgress, StatusNeedsReview}: byHolder | byPerson,
	{StatusInProgress, StatusOpen}:        byHolder | byPerson, // release
	{StatusInProgress, StatusBlocked}:     byHolder | byPerson,
	{StatusInProgress, StatusCancelled}:   byHolder | byPerson,

	{StatusNeedsReview, StatusDone}:       byPerson, // accept
	{StatusNeedsReview, StatusInProgress}: byPerson, // send back
	{StatusNeedsReview, StatusBlocked}:    byHolder | byPerson,
	{StatusNeedsReview, StatusCancelled}:  byHolder | byPerson,

	{StatusBlocked, StatusInProgress}: byHolder | byPerson, // resume
	{StatusBlocked, StatusOpen}:       byHolder | byPerson, // release
	{StatusBlocked, StatusCancelled}:  byHolder | byPerson,
}

// allowed reports whether actor a may move bounty b to status to.
func allowed(a Actor, b *Bounty, to Status) error {
	w, ok := moves[move{b.Status, to}]
	if !ok {
		return fmt.Errorf("%w: %s to %s is not a move", ErrNotAllowed, b.Status, to)
	}
	switch {
	case a.Kind == Person && w&byPerson != 0:
		return nil
	case a.Kind == Agent && w&byHolder != 0 && b.ClaimedBy == a.Name:
		return nil
	}
	return fmt.Errorf("%w: %s may not move %s from %s to %s", ErrNotAllowed, a, b.ID, b.Status, to)
}

// Moves lists the statuses actor a may move bounty b to right now, in
// column order. The UI shows a button for each. Claiming and assigning are
// not included; they have their own calls.
func Moves(a Actor, b *Bounty) []Status {
	var out []Status
	for _, to := range AllStatuses {
		if allowed(a, b, to) == nil {
			out = append(out, to)
		}
	}
	return out
}

// visible reports whether actor a may see bounty b. A proposed bounty is
// hidden from every agent except the one that proposed it.
func visible(a Actor, b *Bounty) bool {
	return a.Kind == Person || b.Status != StatusProposed || b.CreatedBy == a.Name
}

// leased reports whether a status carries a lease. Only claimed and
// in-progress work can lapse; work waiting for review or blocked on
// something keeps its holder.
func leased(s Status) bool {
	return s == StatusClaimed || s == StatusInProgress
}
