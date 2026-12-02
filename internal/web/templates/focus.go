package templates

import (
	"strconv"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

const (
	laneClass   = "min-w-0 rounded-md bg-paper-alt p-2"
	laneHeading = "mb-2 flex items-center gap-1.5 px-1 text-xs font-semibold uppercase tracking-wider text-muted"
	moreClass   = "cursor-pointer list-none px-1 text-xs text-muted hover:text-accent [&::-webkit-details-marker]:hidden"
	// flightSubhead heads a group within Working now.
	flightSubhead = "mb-1 mt-3 flex items-center gap-1.5 px-1 text-xs text-muted"
	// sessionWaitLine is a session block's second line while it waits on
	// the owner, in the accent.
	sessionWaitLine = "flex h-row min-w-0 items-center gap-2 pl-4 text-xs font-semibold text-accent"
)

// focusGrid is #focus's grid: three equal lanes from md, and while
// sessions are live, Working now about 1.6 times the others from 960 px.
func focusGrid(fo board.Focus) string {
	if len(fo.Sessions) > 0 {
		// The range keeps md's equal lanes from outranking the wider one.
		return "mt-6 grid gap-4 md:max-[959px]:grid-cols-3 min-[960px]:grid-cols-[1.6fr_1fr_1fr]"
	}
	return "mt-6 grid gap-4 md:grid-cols-3"
}

// nothingReady is the empty Next lane, naming Needs decision when the
// project has that status.
func nothingReady(fo board.Focus) string {
	if fo.NeedsDecision {
		return "Nothing ready. Triage the backlog or check Needs decision."
	}
	return "Nothing ready. Triage the backlog."
}

func flightEmpty(fo board.Focus) bool {
	for _, g := range fo.InFlight {
		if len(g.Cards) > 0 {
			return false
		}
	}
	return true
}

// flightHeader names an in-flight group: its run once runs exist, else
// its status.
func flightHeader(g board.FlightGroup) string {
	if g.Run != "" {
		return g.Run + " · " + g.Maker
	}
	return g.Status.Name
}

// splitFlight is a Working now group's first board.FocusFlight tickets and
// the rest.
func splitFlight(cs []board.Card) (shown, rest []board.Card) {
	if len(cs) <= board.FocusFlight {
		return cs, nil
	}
	return cs[:board.FocusFlight], cs[board.FocusFlight:]
}

// sessionWaitWhat is the decision a session waits on: its kind and
// subject, "plan approval VAQ-12".
func sessionWaitWhat(s board.NowSession) string {
	if s.DecisionSubject == "" {
		return s.DecisionKind
	}
	return s.DecisionKind + " " + s.DecisionSubject
}

// sessionDetail is a working or quiet session's second line after its
// branch: the doing line (or a newer work log entry's first line, V-R11),
// then "quiet for 34m" when quiet.
func sessionDetail(s board.NowSession, now time.Time) string {
	var parts []string
	if line := s.DoingLine(); line != "" {
		parts = append(parts, line)
	}
	if s.State == board.NowQuietState {
		parts = append(parts, "quiet for "+timefmt.Short(now.Sub(s.ActiveAt)))
	}
	return strings.Join(parts, " · ")
}

// nowEventAt is a last line's event time in Unix seconds, "0" for none: a
// fetched commit is shown over the line only when it is newer.
func nowEventAt(ev *board.NowEvent) string {
	if ev == nil {
		return "0"
	}
	return strconv.FormatInt(ev.At.Unix(), 10)
}

// sessionQuiet is "quiet for 34m" for a quiet session, else "".
func sessionQuiet(s board.NowSession, now time.Time) string {
	if s.State == board.NowQuietState {
		return "quiet for " + timefmt.Short(now.Sub(s.ActiveAt))
	}
	return ""
}

// joinDot is s after a middle dot when something precedes it.
func joinDot(after bool, s string) string {
	if after {
		return " · " + s
	}
	return s
}

// nowLastClass is a Working now block's last line: from 1100 px on Focus,
// at every width on Live (X-R4).
func nowLastClass(wide bool) string {
	if wide {
		return "flex h-row min-w-0 items-center gap-2 pl-4 text-xs text-muted"
	}
	return "hidden h-row min-w-0 items-center gap-2 pl-4 text-xs text-muted min-[1100px]:flex"
}

// NowCommit is the newest commit on a session's branch, for NowLast.
type NowCommit struct {
	Subject string
	At      time.Time
}

// eventVerbs say what a session's newest event did, before its ticket.
var eventVerbs = map[string]string{
	"ticket.created":     "created",
	"ticket.updated":     "updated",
	"ticket.claimed":     "claimed",
	"ticket.released":    "gave up",
	"ticket.moved":       "moved",
	"comment.created":    "commented on",
	"comment.updated":    "edited a comment on",
	"comment.deleted":    "deleted a comment on",
	"work.logged":        "logged work on",
	"attachment.added":   "attached a file to",
	"attachment.deleted": "removed a file from",
	"link.created":       "linked",
	"link.deleted":       "unlinked",
	"plan.created":       "saved a plan for",
	"plan.revised":       "revised the plan for",
	"brief.created":      "wrote the brief",
	"brief.revised":      "revised the brief",
	"decision.asked":     "asked about",
	"decision.ruled":     "made a ruling on",
	"decision.withdrawn": "withdrew a decision on",
	"ref.added":          "added a reference to",
	"ref.removed":        "removed a reference from",
	"session.started":    "started",
}

// eventWords is a session's newest event in words: "claimed VAQ-12".
func eventWords(ev *board.NowEvent) string {
	w, ok := eventVerbs[ev.Kind]
	if !ok {
		w = strings.ReplaceAll(strings.ReplaceAll(ev.Kind, ".", " "), "_", " ")
	}
	if ev.TicketKey != "" {
		w += " " + ev.TicketKey
	}
	return w
}

// ticketCount is "1 ticket" or "N tickets".
func ticketCount(n int) string {
	if n == 1 {
		return "1 ticket"
	}
	return itoa(int64(n)) + " tickets"
}

// flightKeep names a group's "more" disclosure for app.js to keep open.
func flightKeep(g board.FlightGroup) string {
	if g.Run != "" {
		return "run-" + g.Run
	}
	return g.Status.ID
}
