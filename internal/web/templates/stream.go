package templates

import (
	"fmt"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
)

// StreamGap is the quiet that ends an agent's run on a ticket.
const StreamGap = 15 * time.Minute

// StreamLine is one line of Live's stream: a run of an agent's events on
// one ticket folded, or one event.
type StreamLine struct {
	// At is the newest event's time.
	At                        time.Time
	Actor, ActorID, Key, Href string
	// Parts is a folded run's "6 log entries", "2 comments"… in X-R5's
	// order; nil for a single event, which reads as Sentence.
	Parts    []string
	Sentence []SentencePart
}

type streamRun struct {
	idx    int // the line's index in the output
	actor  string
	oldest time.Time
	evs    []EventView
}

// FoldStream folds evs, newest first, into Live's stream (X-R1, X-R5): an
// agent's consecutive events on one ticket (with none, in one project)
// are one line; another actor's event on that ticket, or more than gap
// between neighbours, ends the run. Events of other tickets in between
// don't. A person's events are one line each, and reorders stay out.
func FoldStream(evs []EventView, gap time.Duration) []StreamLine {
	var out []StreamLine
	var runs []*streamRun
	open := map[string]*streamRun{}
	for _, e := range evs {
		if e.Kind == core.EvTicketReordered {
			continue
		}
		sc := e.TicketKey
		if sc == "" {
			sc = "project:" + e.ProjectKey
		}
		if r := open[sc]; r != nil && r.actor != e.ActorID {
			delete(open, sc)
		}
		if e.ActorKind == "agent" {
			if r := open[sc]; r != nil && r.oldest.Sub(e.At) <= gap {
				r.evs = append(r.evs, e)
				r.oldest = e.At
				continue
			}
			r := &streamRun{idx: len(out), actor: e.ActorID, oldest: e.At, evs: []EventView{e}}
			open[sc] = r
			runs = append(runs, r)
		}
		href := ""
		if e.TicketKey != "" {
			href = "/t/" + e.TicketKey
		}
		out = append(out, StreamLine{At: e.At, Actor: e.Actor, ActorID: e.ActorID, Key: e.TicketKey,
			Href: href, Sentence: EventParts(e)})
	}
	for _, r := range runs {
		if len(r.evs) > 1 {
			out[r.idx].Sentence = nil
			out[r.idx].Parts = streamParts(r.evs)
		}
	}
	return out
}

// streamParts counts a run's events in X-R5's order; evs is newest first.
func streamParts(evs []EventView) []string {
	var logs, comments, other int
	var plan, moved string
	var claimed, gaveUp, lapsed bool
	for _, e := range evs {
		switch e.Kind {
		case core.EvWorkLogged:
			logs++
		case core.EvCommentCreated:
			comments++
		case core.EvPlanCreated, core.EvPlanRevised:
			n, ok := e.Payload["revision"].(float64)
			switch {
			case plan != "":
			case ok:
				plan = fmt.Sprintf("plan rev %d", int64(n))
			default:
				other++
			}
		case core.EvTicketClaimed:
			claimed = true
		case core.EvTicketReleased:
			gaveUp = true
		case core.EvClaimLapsed:
			lapsed = true
		case core.EvTicketUpdated:
			if _, to, ok := change(e.Payload, "status"); ok && moved == "" {
				moved = "moved to " + to
			} else {
				other++
			}
		default:
			other++
		}
	}
	var parts []string
	count := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	count(logs, "log entry", "log entries")
	count(comments, "comment", "comments")
	if plan != "" {
		parts = append(parts, plan)
	}
	if moved != "" {
		parts = append(parts, moved)
	}
	if claimed {
		parts = append(parts, "claimed")
	}
	if gaveUp {
		parts = append(parts, "gave up")
	}
	if lapsed {
		parts = append(parts, "claim lapsed")
	}
	count(other, "other change", "other changes")
	return parts
}
