package templates

import (
	"net/url"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// nowHref is where a Now row leads: its project's Focus, at the session's
// block. The project is the ticket's, else the first by key of those its
// repo holds.
func nowHref(s board.NowSession) string {
	return "/p/" + url.PathEscape(s.ProjectKeys[0]) + "#session-" + url.PathEscape(s.Name)
}

// nowPlainRow is a Now row with no project to open: a sidebar row that
// isn't a link.
const nowPlainRow = "flex h-nav min-w-0 items-center gap-2 rounded-sm px-2 text-sm text-ink/80"

// nowDotClass is the state's dot: accent while the session waits on the
// owner, warn when quiet, muted while working.
func nowDotClass(st board.NowState) string {
	const dot = "h-2 w-2 shrink-0 rounded-full "
	switch st {
	case board.NowDecision, board.NowTerminal:
		return dot + "bg-accent"
	case board.NowQuietState:
		return dot + "bg-warn"
	}
	return dot + "bg-muted"
}

func nowEndClass(st board.NowState) string {
	const end = "ml-auto shrink-0 font-mono text-xs "
	if st == board.NowDecision || st == board.NowTerminal {
		return end + "font-semibold text-accent"
	}
	return end + "text-muted"
}

// nowEnd is a Now row's end text: "you", "terminal", how long quiet, or
// how long live.
func nowEnd(s board.NowSession, now time.Time) string {
	switch s.State {
	case board.NowDecision:
		return "you"
	case board.NowTerminal:
		return "terminal"
	case board.NowQuietState:
		return timefmt.Short(now.Sub(s.ActiveAt))
	}
	return timefmt.Short(now.Sub(s.StartedAt))
}

// nowTitle says the row's state in words (its tooltip).
func nowTitle(s board.NowSession, now time.Time) string {
	switch s.State {
	case board.NowDecision:
		what := s.DecisionKind
		if s.DecisionSubject != "" {
			what += " " + s.DecisionSubject
		}
		return s.Name + " · Waiting on you: " + what
	case board.NowTerminal:
		return s.Name + " · Waiting on you in the terminal"
	case board.NowQuietState:
		return s.Name + " · quiet for " + timefmt.Short(now.Sub(s.ActiveAt))
	}
	return s.Name
}
