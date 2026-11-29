package board

import "time"

// Clock tells the board what time it is. The board never calls time.Now
// itself, so tests can pass a fake clock and jump ahead instead of waiting
// for a lease to run out.
type Clock interface {
	Now() time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// SystemClock is the real wall clock.
var SystemClock Clock = systemClock{}

// Times are stored as Unix milliseconds.
func toMS(t time.Time) int64 { return t.UnixMilli() }

func fromMS(ms int64) time.Time { return time.UnixMilli(ms) }
