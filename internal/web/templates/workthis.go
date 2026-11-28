package templates

import (
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// WorkStep is what Work this offers for a ticket (VAQ-232).
type WorkStep string

// The steps; "" offers nothing.
const (
	WorkPlan     WorkStep = "plan"
	WorkWork     WorkStep = "work"
	WorkContinue WorkStep = "continue"
)

// WorkThis is a ticket's Work this: the line to paste into a terminal
// session for its step (Prompt, with Command the plain command under it,
// "" for Work it and Continue it until the work prompt exists, ruling
// Z-R7); or the live session that holds it; or, with neither, the note of
// a live claim whose session has ended. All empty: nothing is shown.
type WorkThis struct {
	Step            WorkStep
	Prompt, Command string
	Held            *board.NowSession
	ClaimNote       string
	// At is when it was decided, for the held session's age.
	At time.Time
}

// Shown says whether there is anything to draw.
func (w WorkThis) Shown() bool {
	return w.Step != "" || w.Held != nil || w.ClaimNote != ""
}

// workWaits says whether the holding session waits on the owner.
func workWaits(s *board.NowSession) bool {
	return s.State == board.NowDecision || s.State == board.NowTerminal
}

// workHeldAge is how long the holding session has waited, else been live.
func workHeldAge(s *board.NowSession, now time.Time) string {
	if workWaits(s) && !s.WaitingSince.IsZero() {
		return timefmt.Short(now.Sub(s.WaitingSince))
	}
	return timefmt.Short(now.Sub(s.StartedAt))
}

// workHeldHref is the holding session's Focus block, "" when it has no
// project to open.
func workHeldHref(s *board.NowSession) string {
	if len(s.ProjectKeys) == 0 {
		return ""
	}
	return nowHref(*s)
}
