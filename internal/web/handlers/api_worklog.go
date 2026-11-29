package handlers

import (
	"net/http"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

const (
	defaultWorkLog = 50
	maxWorkLog     = 200
)

func workLogDTO(w gen.WorkLog, key, author string) api.WorkLogEntry {
	return api.WorkLogEntry{ID: w.ID, Ticket: key, Author: author, Body: w.Body, At: w.At}
}

// APIWorkLogList is GET /api/v1/tickets/{ticket}/work-log?limit=N: a
// ticket's entries, newest first, under the ticket's key now.
func APIWorkLogList(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := apiTicket(w, r, d)
		if !ok {
			return
		}
		rows, err := d.R.ListWorkLog(r.Context(), gen.ListWorkLogParams{TicketID: t.ID, Max: limitParam(r, defaultWorkLog, maxWorkLog)})
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		key := ticketKey(p, t.Number)
		out := api.WorkLog{Entries: make([]api.WorkLogEntry, 0, len(rows))}
		for _, row := range rows {
			name := row.AuthorName
			if row.AuthorDisplayName != "" {
				name = row.AuthorDisplayName
			}
			out.Entries = append(out.Entries, workLogDTO(gen.WorkLog{ID: row.ID, TicketID: row.TicketID, ActorID: row.ActorID, Body: row.Body, At: row.At}, key, name))
		}
		api.WriteJSON(w, http.StatusOK, out)
	}
}

// APIWorkLogCreate is POST /api/v1/tickets/{ticket}/work-log {body}; the
// answer carries a warning when someone else holds a live claim.
func APIWorkLogCreate(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := apiTicket(w, r, d)
		if !ok {
			return
		}
		var in struct{ Body string }
		if f := api.Decode(r, &in); f != nil {
			api.WriteFailure(w, f)
			return
		}
		a := apiActor(r)
		e, err := d.Core.AddWorkLog(r.Context(), a.ID, t.ID, in.Body)
		if err != nil {
			apiCoreFail(w, r, d, p, err)
			return
		}
		out := workLogDTO(e, ticketKey(p, t.Number), core.ActorName(a))
		if _, _, out.Warning, err = ticketClaim(r, d, t); err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusCreated, out)
	}
}
