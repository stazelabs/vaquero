package handlers

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// eventsAsked is the filters of the activity page, `GET /api/v1/events`,
// the CLI and MCP as typed (ruling X-R12). Each field is the raw value.
type eventsAsked struct {
	Project, Who, Ticket, From, To string
	Kinds                          []string
}

// eventsProblem is a value that means nothing: the field it came in, and
// the sentence the web page shows and the API answers with.
type eventsProblem struct{ Field, Message, Value string }

// eventsResolved is eventsAsked turned into a filter.
type eventsResolved struct {
	Filter appdb.EventFilter
	// Ticket is the ticket filter's key now, "" when none.
	Ticket string
	// Overrode is true when the ticket's whole history replaced a project
	// filter.
	Overrode bool
	Problems []eventsProblem
}

// splitKinds is the kind parameter's values, each a group or a comma
// separated list of them, as one list.
func splitKinds(values []string) []string {
	var out []string
	for _, v := range values {
		for s := range strings.SplitSeq(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// resolveEvents checks each filter against the data. Values it can't use
// are problems, one per field; a read that fails is err.
func resolveEvents(ctx context.Context, d Deps, a eventsAsked) (res eventsResolved, err error) {
	bad := func(field, msg string) {
		res.Problems = append(res.Problems, eventsProblem{Field: field, Message: msg})
	}
	if v := strings.TrimSpace(a.Project); v != "" {
		p, err := d.R.GetProjectByKey(ctx, strings.ToUpper(v))
		switch {
		case errors.Is(err, sql.ErrNoRows):
			bad("project", "No project "+strings.ToUpper(v)+".")
		case err != nil:
			return res, err
		default:
			res.Filter.ProjectID = p.ID
		}
	}
	switch v := strings.TrimSpace(a.Who); {
	case v == "":
	case v == "owner":
		res.Filter.People = true
	case v == "agents":
		res.Filter.Agents = true
	default:
		name := strings.TrimPrefix(v, "agent:")
		ac, err := d.R.GetActorByKindName(ctx, gen.GetActorByKindNameParams{Kind: "agent", Name: name})
		switch {
		case errors.Is(err, sql.ErrNoRows):
			bad("who", "Nobody called "+name+" has made a change.")
		case err != nil:
			return res, err
		default:
			res.Filter.ActorID = ac.ID
		}
	}
	var kinds []string
	for _, slug := range a.Kinds {
		if slug == "" {
			continue
		}
		g, ok := core.KindGroupFor(slug)
		if !ok {
			res.Problems = append(res.Problems, eventsProblem{"kind", "No kind of change called " + slug + ".", slug})
			continue
		}
		for _, k := range g.Kinds {
			if !slices.Contains(kinds, k) {
				kinds = append(kinds, k)
			}
		}
	}
	res.Filter.Kinds = kinds
	if v := strings.TrimSpace(a.Ticket); v != "" {
		key, ok := core.ParseTicketKey(v)
		var t gen.Ticket
		var p gen.Project
		var terr error
		if ok {
			t, p, terr = d.Core.ResolveTicket(ctx, d.R, key)
		}
		switch {
		case !ok || errors.Is(terr, core.ErrNotFound):
			bad("ticket", "No ticket "+v+".")
		case terr != nil:
			return res, terr
		default:
			res.Filter.TicketID = t.ID
			res.Ticket = core.TicketKey{Project: p.Key, Number: t.Number}.String()
			if res.Filter.ProjectID != "" {
				res.Overrode = true
			}
			res.Filter.ProjectID = ""
		}
	}
	var from, to time.Time
	var haveFrom, haveTo bool
	day := func(field, v string) (time.Time, bool) {
		t, err := timefmt.ParseDay(v)
		if err != nil {
			bad(field, v+" isn't a date; use YYYY-MM-DD.")
			return t, false
		}
		return t, true
	}
	if v := strings.TrimSpace(a.From); v != "" {
		from, haveFrom = day("from", v)
	}
	if v := strings.TrimSpace(a.To); v != "" {
		to, haveTo = day("to", v)
	}
	if haveFrom && haveTo && from.After(to) {
		bad("from", "From is after To.")
	}
	if haveFrom {
		res.Filter.From = timefmt.Format(from)
	}
	if haveTo {
		res.Filter.To = timefmt.Format(to.AddDate(0, 0, 1))
	}
	return res, nil
}
