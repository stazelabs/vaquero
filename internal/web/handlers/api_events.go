package handlers

import (
	"context"
	"net/http"
	"slices"
	"strconv"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// eventsFiltered reports whether the request asks for any of the filters
// or the before bound; without them /events answers as it always did.
func eventsFiltered(r *http.Request) bool {
	q := r.URL.Query()
	return slices.ContainsFunc([]string{"project", "who", "kind", "ticket", "from", "to", "before"}, q.Has)
}

// apiEventsFiltered is GET /events with filters (VAQ-176, ruling X-R12):
// always oldest first. after reads the page just above it, before the page
// just below it, newest the newest few of what matches; Vaquero-More says
// more match in the direction read.
func apiEventsFiltered(w http.ResponseWriter, r *http.Request, d Deps, newestSeq int64) {
	ctx := r.Context()
	q := r.URL.Query()
	a := eventsAsked{Project: q.Get("project"), Who: q.Get("who"), Ticket: q.Get("ticket"), From: q.Get("from"), To: q.Get("to")}
	a.Kinds = splitKinds(q["kind"])
	res, err := resolveEvents(ctx, d, a)
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return
	}
	fields := map[string]string{}
	for _, p := range res.Problems {
		if _, dup := fields[p.Field]; !dup {
			fields[p.Field] = p.Message
		}
	}
	var before int64
	if q.Has("before") {
		n, perr := strconv.ParseInt(q.Get("before"), 10, 64)
		switch {
		case perr != nil || n < 1:
			fields["before"] = "before is a sequence number: pass the lowest seq you have."
		case q.Get("after") != "" && q.Get("after") != "0":
			fields["before"] = "Use before or after, not both."
		default:
			before = n
		}
	}
	if len(fields) > 0 {
		f := api.Fail(http.StatusUnprocessableEntity, "invalid", "Some filters can't be used.")
		if len(fields) == 1 {
			for _, m := range fields {
				f.Message = m
			}
		}
		f.Fields = fields
		api.WriteFailure(w, f)
		return
	}
	f := res.Filter
	f.Limit = int(limitParam(r, 100, maxAPIList))
	after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
	newest := false
	if n, perr := strconv.ParseInt(q.Get("newest"), 10, 64); perr == nil && n > 0 {
		newest = true
		f.Limit = int(min(n, maxAPIList))
	}
	switch {
	case before > 0:
		f.Before, f.Oldest = before, true
	case newest:
	case after > 0:
		f.After, f.Oldest = after, true
	default:
		f.Oldest = true
	}
	rows, more, err := appdb.ListEventsFiltered(ctx, d.RDB, f)
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return
	}
	if newest {
		slices.Reverse(rows)
	}
	list := make([]gen.ListEventsAfterRow, len(rows))
	for i, e := range rows {
		list[i] = gen.ListEventsAfterRow(e.ListEventsRow)
	}
	out, err := apiEventList(ctx, d, list)
	if err != nil {
		apiFail(w, r, d, api.Internal(), err)
		return
	}
	w.Header().Set("Vaquero-Seq", strconv.FormatInt(newestSeq, 10))
	if more {
		w.Header().Set("Vaquero-More", "true")
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// apiEventList is the API's answer for a list of events, old path and
// filtered path alike: each event's sentence, payload and meta.
func apiEventList(ctx context.Context, d Deps, rows []gen.ListEventsAfterRow) ([]api.Event, error) {
	views := make([]templates.EventView, len(rows))
	for i, e := range rows {
		views[i] = templates.EventView{Actor: e.ActorName, Kind: e.Kind, ProjectKey: e.ProjectKey, TicketTitle: e.TicketTitle,
			Payload: templates.ParsePayload(e.Payload)}
		if e.TicketNumber > 0 {
			views[i].TicketKey = core.TicketKey{Project: e.TicketProjectKey, Number: e.TicketNumber}.String()
		}
	}
	if err := resolveLinkTargets(ctx, d, views); err != nil {
		return nil, err
	}
	out := make([]api.Event, len(rows))
	for i, e := range rows {
		ev := views[i]
		at := e.At
		if parsed, err := timefmt.Parse(e.At); err == nil {
			at = timefmt.Format(parsed)
		}
		out[i] = api.Event{Seq: e.Seq, At: at, Actor: e.ActorName, Kind: e.Kind, Project: e.ProjectKey,
			Ticket: ev.TicketKey, Text: templates.EventSentence(ev), Payload: apiPayload(ev.Payload), Meta: eventMeta(e.Meta)}
	}
	return out, nil
}
