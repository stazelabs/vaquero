package handlers

import (
	"net/http"
	"slices"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// ticketFacts is what Work this needs to know of a ticket: its key, its
// status's category, whether its project has the workflow on, whether it
// is Ready (the board's rule, and with the workflow on its readiness too)
// and its claim as stored (it may have lapsed and not yet been swept).
type ticketFacts struct {
	Key, Category                      string
	Workflow, Ready                    bool
	ClaimantID, Claimant, ClaimExpires string
}

// claimLive says whether the ticket's claim is held at now.
func (t ticketFacts) claimLive(now time.Time) bool {
	if t.ClaimantID == "" {
		return false
	}
	end, err := timefmt.Parse(t.ClaimExpires)
	return err == nil && end.After(now)
}

// cardFacts are a Focus card's facts, its status's category given.
func cardFacts(p gen.Project, k board.Card, category string) ticketFacts {
	return ticketFacts{Key: k.Key, Category: category, Workflow: p.Workflow == 1, Ready: k.Ready,
		ClaimantID: k.ClaimantID, Claimant: k.ClaimedBy, ClaimExpires: k.ClaimExpiresAt}
}

// workThis is a ticket's Work this (VAQ-232), decided in order: a live
// session that claims it or waits on a decision naming it holds it; a live
// claim with no live session shows its claim note; with the workflow on,
// planning work (the needs-a-plan queue's own predicate) is Plan it, on
// the ticket the queue keys it by; a Ready ticket is Work it; an
// in-progress one with no live claim is Continue it; anything else shows
// nothing. rd is the readiness the caller already read (nil for none).
func workThis(t ticketFacts, rd *readiness.Readiness, sessions []board.NowSession, now time.Time) templates.WorkThis {
	out := templates.WorkThis{At: now}
	for i := range sessions {
		s := &sessions[i]
		if slices.Contains(s.Claims, t.Key) || (s.State == board.NowDecision && s.Ticket != nil && s.Ticket.Key == t.Key) {
			out.Held = s
			return out
		}
	}
	if t.claimLive(now) {
		out.ClaimNote = templates.ClaimNote(t.ClaimantID, t.Claimant, t.ClaimExpires, "", now, "")
		return out
	}
	switch {
	case t.Workflow && rd != nil && readiness.PlanningWork(*rd):
		target := readiness.PlanTarget(*rd, t.Key)
		out.Step = templates.WorkPlan
		out.Prompt = "/mcp__vaquero__plan " + target
		out.Command = "vaquero workflow plan --ticket " + target
	case t.Ready:
		out.Step = templates.WorkWork
		out.Prompt = "Claim " + t.Key + " with claim_ticket and work it."
	case t.Category == "in_progress":
		out.Step = templates.WorkContinue
		out.Prompt = "Claim " + t.Key + " with claim_ticket and continue it."
	}
	return out
}

// ticketWork is the ticket page's Work this: the board's row for t (its
// Ready and claim), the readiness the page read (rd, nil for none) and the
// live sessions the sidebar read.
func ticketWork(r *http.Request, d Deps, t gen.Ticket, p gen.Project, key string, rd *readiness.Readiness, now time.Time) (templates.WorkThis, error) {
	rows, err := d.R.ListBoardTickets(r.Context(), gen.ListBoardTicketsParams{ProjectID: p.ID, TicketID: sqlNull(t.ID)})
	if err != nil {
		return templates.WorkThis{}, err
	}
	f := ticketFacts{Key: key, Workflow: p.Workflow == 1}
	for _, row := range rows {
		f.Category, f.Ready = row.StatusCategory, row.Ready && (!f.Workflow || (rd != nil && rd.Ready))
		f.ClaimantID, f.Claimant, f.ClaimExpires = row.ClaimantID, row.ClaimantName, row.ClaimExpiresAt
	}
	return workThis(f, rd, templates.NavOf(r.Context()).Now, now), nil
}

// focusWork is Work this for each of Focus's Next cards (todos), by key,
// from the readiness Focus already read.
func focusWork(fo board.Focus, now time.Time) map[string]templates.WorkThis {
	out := map[string]templates.WorkThis{}
	for _, cs := range [][]board.Card{fo.Next, fo.NextRest} {
		for _, k := range cs {
			out[k.Key] = workThis(cardFacts(fo.Project, k, "todo"), k.Readiness, fo.Sessions, now)
		}
	}
	return out
}
