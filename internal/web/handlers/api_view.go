package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// viewParam reads a write's ?view=: "summary" asks for the short answer
// (api.TicketBrief), "" or "full" for the whole ticket. Any other view is
// answered here with a 422, before anything is written.
func viewParam(w http.ResponseWriter, r *http.Request) (summary, ok bool) {
	switch v := r.URL.Query().Get("view"); v {
	case "", "full":
		return false, true
	case "summary":
		return true, true
	default:
		msg := "No view " + v + ". Use full or summary."
		f := api.Fail(http.StatusUnprocessableEntity, "invalid", msg)
		f.Fields = map[string]string{"view": msg}
		api.WriteFailure(w, f)
		return false, false
	}
}

// ticketBrief is t's short answer, read from the board query's row for it
// so the claim matches every other answer.
func ticketBrief(r *http.Request, d Deps, t gen.Ticket, p gen.Project) (api.TicketBrief, error) {
	return ticketBriefFor(r.Context(), d, apiActor(r).ID, t, p)
}

// ticketBriefFor is ticketBrief for an actor, with no request (the bulk
// code runs for the web too).
func ticketBriefFor(ctx context.Context, d Deps, actorID string, t gen.Ticket, p gen.Project) (api.TicketBrief, error) {
	rows, err := d.R.ListBoardTickets(ctx, gen.ListBoardTicketsParams{ProjectID: p.ID, TicketID: sqlNull(t.ID)})
	if err != nil {
		return api.TicketBrief{}, err
	}
	if len(rows) != 1 {
		return api.TicketBrief{}, fmt.Errorf("brief of ticket %s: %d rows", t.ID, len(rows))
	}
	row := rows[0]
	return api.TicketBrief{Key: ticketKey(p, row.Number), Status: row.StatusName, Category: row.StatusCategory, Version: row.Version,
		Assignee: row.AssigneeName, ClaimedBy: row.ClaimantName, ClaimExpiresAt: row.ClaimExpiresAt,
		Warning: templates.ClaimNote(row.ClaimantID, row.ClaimantName, row.ClaimExpiresAt, actorID, d.Now(), ".")}, nil
}

// claimWarning is what a write's answer says when someone other than the
// caller holds a live claim on the ticket: "Claimed by bot until 12:15
// UTC." Claims are advisory, so the write itself went through. "" when the
// caller holds the claim or nobody does.
func claimWarning(r *http.Request, d Deps, claimantID, claimant, expires string) string {
	return templates.ClaimNote(claimantID, claimant, expires, apiActor(r).ID, d.Now(), ".")
}

// ticketClaim is the claim on t as a write's answer names it: the
// claimant, the lease's end and claimWarning's note; all "" when nobody
// holds it.
func ticketClaim(r *http.Request, d Deps, t gen.Ticket) (claimant, expires, warning string, err error) {
	if !t.ClaimedBy.Valid {
		return "", "", "", nil
	}
	a, err := d.R.GetActor(r.Context(), t.ClaimedBy.String)
	if err != nil {
		return "", "", "", err
	}
	return core.ActorName(a), t.ClaimExpiresAt.String, claimWarning(r, d, a.ID, core.ActorName(a), t.ClaimExpiresAt.String), nil
}

// writeTicketView answers a write with t: the short answer when summary,
// else the whole ticket.
func writeTicketView(w http.ResponseWriter, r *http.Request, d Deps, t gen.Ticket, p gen.Project, status int, summary bool) {
	writeTicketViewWarning(w, r, d, t, p, status, summary, "")
}

// writeTicketViewWarning is writeTicketView with another warning (more,
// "" for none) after the claim's, joined with a space.
func writeTicketViewWarning(w http.ResponseWriter, r *http.Request, d Deps, t gen.Ticket, p gen.Project, status int, summary bool, more string) {
	join := func(a, b string) string { return strings.TrimSpace(a + " " + b) }
	if !summary {
		out, err := ticketDTO(r, d, t, p)
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		out.Warning = join(claimWarning(r, d, t.ClaimedBy.String, out.ClaimedBy, out.ClaimExpiresAt), more)
		api.WriteJSON(w, status, out)
		return
	}
	b, err := ticketBrief(r, d, t, p)
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return
	}
	b.Warning = join(b.Warning, more)
	api.WriteJSON(w, status, b)
}
