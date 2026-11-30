package handlers

import (
	"encoding/json"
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
// Plannable is whether its plan target (readiness.PlanTarget) is open for
// planning as the needs-a-plan queue reads it (ListPlanTargets:
// unassigned, unclaimed, not done or cancelled, no open plan approval or
// question naming it); plannableTargets reads it. EpicReady is an epic's
// Ready (V-R19): the board's epic_ready (a todo, unassigned and unclaimed,
// with open sub-tickets and nothing open blocking it, its ancestors or,
// from outside it, its sub-tickets, none of them assigned or claimed), and
// with the workflow on its own readiness ready and no open todo
// sub-ticket with a readiness reason (VAQ-259).
type ticketFacts struct {
	Key, Category                         string
	Workflow, Ready, EpicReady, Plannable bool
	ClaimantID, Claimant, ClaimExpires    string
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
// planning work whose target the queue would list (the queue's own
// predicate and Plannable) is Plan it, on the ticket the queue keys it by;
// a Ready ticket or epic is Work it; an in-progress one with no live claim
// is Continue it, both through the work prompt (V-R19); anything else
// shows nothing. rd is the readiness the caller already read (nil for
// none).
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
	case t.Workflow && t.Plannable && rd != nil && readiness.PlanningWork(*rd):
		target := readiness.PlanTarget(*rd, t.Key)
		out.Step = templates.WorkPlan
		out.Prompt = "/mcp__vaquero__plan " + target
		out.Command = "vaquero workflow plan --ticket " + target
	case t.Ready || t.EpicReady:
		out.Step = templates.WorkWork
		out.Prompt, out.Command = workLine(t.Key)
	case t.Category == "in_progress":
		out.Step = templates.WorkContinue
		out.Prompt, out.Command = workLine(t.Key)
	}
	return out
}

// workLine is the work prompt's line for key and its plain command.
func workLine(key string) (prompt, command string) {
	return "/mcp__vaquero__work " + key, "vaquero workflow work --ticket " + key
}

// ticketWork is the ticket page's Work this: the board's row for t (its
// Ready, epic_ready and claim), the readiness the page read (rd, nil for none) and the
// live sessions the sidebar read.
func ticketWork(r *http.Request, d Deps, t gen.Ticket, p gen.Project, key string, rd *readiness.Readiness, now time.Time) (templates.WorkThis, error) {
	rows, err := d.R.ListBoardTickets(r.Context(), gen.ListBoardTicketsParams{ProjectID: p.ID, TicketID: sqlNull(t.ID)})
	if err != nil {
		return templates.WorkThis{}, err
	}
	f := ticketFacts{Key: key, Workflow: p.Workflow == 1}
	for _, row := range rows {
		ok := !f.Workflow || (rd != nil && rd.Ready)
		f.Category, f.Ready, f.EpicReady = row.StatusCategory, row.Ready && ok, row.EpicReady && ok
		f.ClaimantID, f.Claimant, f.ClaimExpires = row.ClaimantID, row.ClaimantName, row.ClaimExpiresAt
	}
	if f.EpicReady && f.Workflow {
		// VAQ-259: no open todo sub-ticket may give a readiness reason.
		ids, err := d.R.ListOpenTodoDescendants(r.Context(), sqlNull(t.ID))
		if err != nil {
			return templates.WorkThis{}, err
		}
		subs, err := readiness.CheckAll(r.Context(), d.R, d.files(), ids)
		if err != nil {
			return templates.WorkThis{}, err
		}
		for _, sr := range subs {
			if !sr.Ready {
				f.EpicReady = false
			}
		}
	}
	if f.Workflow && rd != nil && readiness.PlanningWork(*rd) {
		target := readiness.PlanTarget(*rd, key)
		open, err := plannableTargets(r, d, []string{target})
		if err != nil {
			return templates.WorkThis{}, err
		}
		f.Plannable = open[target]
	}
	return workThis(f, rd, templates.NavOf(r.Context()).Now, now), nil
}

// focusWork is Work this for each of Focus's Next cards (todos), by key,
// from the readiness Focus already read, with one read for every card's
// plan target.
func focusWork(r *http.Request, d Deps, fo board.Focus, now time.Time) (map[string]templates.WorkThis, error) {
	var cards []board.Card
	var targets []string
	for _, cs := range [][]board.Card{fo.Next, fo.NextRest} {
		for _, k := range cs {
			cards = append(cards, k)
			if fo.Project.Workflow == 1 && k.Readiness != nil && readiness.PlanningWork(*k.Readiness) {
				targets = append(targets, readiness.PlanTarget(*k.Readiness, k.Key))
			}
		}
	}
	open, err := plannableTargets(r, d, targets)
	if err != nil {
		return nil, err
	}
	out := map[string]templates.WorkThis{}
	for _, k := range cards {
		f := cardFacts(fo.Project, k, "todo")
		if k.Readiness != nil {
			f.Plannable = open[readiness.PlanTarget(*k.Readiness, k.Key)]
		}
		out[k.Key] = workThis(f, k.Readiness, fo.Sessions, now)
	}
	return out, nil
}

// plannableTargets says which of the keys the needs-a-plan queue would
// list as tickets to plan, in one ListPlanTargets read (none for no keys).
func plannableTargets(r *http.Request, d Deps, keys []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(keys) == 0 {
		return out, nil
	}
	b, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	rows, err := d.R.ListPlanTargets(r.Context(), string(b))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.TicketKey] = true
	}
	return out, nil
}
