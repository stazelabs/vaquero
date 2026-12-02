package core

import (
	"context"
	"fmt"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/db/gen"
)

// StepTicket is what the move-on step reads of a ticket a decision names:
// its id, its status's category, and how many open questions other than
// the decision name it (gen.ListStepTickets).
type StepTicket struct {
	ID, Category string
	OtherOpen    int64
}

// MovedTicket is a ticket an answer or a Go moved on, by status name, in
// the event's payload.
type MovedTicket struct {
	TicketID   string `json:"ticket_id"`
	FromStatus string `json:"from_status"`
	ToStatus   string `json:"to_status"`
}

// Step is what moving on does after an answer (VAQ-222). Applies says the
// pair, move on or hold, is offered; Label names where moving on goes
// ("move to Todo", "build it", "merge", "release"); Move is the tickets a
// question moves to Todo (none for an approval, whose step is the asking
// agent's or readiness's to take).
type Step struct {
	Applies bool
	Label   string
	Move    []string
}

// StepFor is the pair's rule. With the workflow off it never applies. A
// question applies when a ticket it names is in a backlog status and no
// other open question names it, and moves each such ticket; an assumption
// (VAQ-345) never does. A plan, merge
// or release approval applies when answered Approve. option is the option
// chosen, or "" to ask whether any option has a step; a ruling never has
// one.
func StepFor(d gen.Decision, workflowOn bool, option string, tickets []StepTicket) Step {
	if !workflowOn {
		return Step{}
	}
	switch d.Kind {
	case DecisionQuestion:
		if d.Basis == BasisAssumed { // confirming an assumption moves nothing
			return Step{}
		}
		var move []string
		for _, t := range tickets {
			if t.Category == "backlog" && t.OtherOpen == 0 {
				move = append(move, t.ID)
			}
		}
		if len(move) == 0 {
			return Step{}
		}
		return Step{Applies: true, Label: "move to Todo", Move: move}
	case DecisionApproval:
		opt := strings.TrimSpace(norm.NFC.String(option))
		if opt != "" && !strings.EqualFold(opt, ApproveLabel) {
			return Step{}
		}
		label := map[string]string{"plan": "build it", "merge": "merge", "release": "release"}[d.Subject]
		if label == "" {
			return Step{}
		}
		return Step{Applies: true, Label: label}
	}
	return Step{}
}

// stepTickets reads the move-on step's view of decision id's tickets.
func stepTickets(ctx context.Context, q *gen.Queries, id string) ([]StepTicket, error) {
	rows, err := q.ListStepTickets(ctx, []string{id})
	if err != nil {
		return nil, fmt.Errorf("step tickets: %w", err)
	}
	out := make([]StepTicket, len(rows))
	for i, r := range rows {
		out[i] = StepTicket{ID: r.TicketID, Category: r.StatusCategory, OtherOpen: r.OtherOpen}
	}
	return out, nil
}

// moveOn takes a question's step: each ticket in ids goes to its project's
// first todo status, at the end of the column, its version raised and
// status_changed_at set to now. It writes no event; the caller's
// decision event carries the moves.
func moveOn(ctx context.Context, q *gen.Queries, ids []string, now string) ([]MovedTicket, error) {
	var out []MovedTicket
	for _, id := range ids {
		t, err := q.GetTicket(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("get ticket: %w", err)
		}
		m, err := moveToCategory(ctx, q, t, "todo", now)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// moveToCategory puts t at the end of its project's first status of
// category, its version raised and status_changed_at set to now, and says
// what moved. It writes no event; the caller's event carries the move.
func moveToCategory(ctx context.Context, q *gen.Queries, t gen.Ticket, category, now string) (MovedTicket, error) {
	from, err := q.GetStatus(ctx, t.StatusID)
	if err != nil {
		return MovedTicket{}, fmt.Errorf("get status: %w", err)
	}
	to, err := q.FirstStatusInCategory(ctx, gen.FirstStatusInCategoryParams{ProjectID: t.ProjectID, Category: category})
	if err != nil {
		return MovedTicket{}, fmt.Errorf("first %s status: %w", category, err)
	}
	max, err := q.MaxPositionInStatus(ctx, to.ID)
	if err != nil {
		return MovedTicket{}, fmt.Errorf("column end: %w", err)
	}
	if err := q.PlaceTicket(ctx, gen.PlaceTicketParams{StatusID: to.ID, Position: max + positionStep, StatusChangedAt: now, UpdatedAt: now, ID: t.ID}); err != nil {
		return MovedTicket{}, fmt.Errorf("place ticket: %w", err)
	}
	return MovedTicket{TicketID: t.ID, FromStatus: from.Name, ToStatus: to.Name}, nil
}
