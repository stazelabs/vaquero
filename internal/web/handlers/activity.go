package handlers

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	appdb "github.com/stazelabs/vaquero/internal/db"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// activityLimit is how many events the activity page shows.
const activityLimit = 100

// Activity is the full history (VAQ-176): every change across every
// project, filtered in the address and paged by sequence.
func Activity(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { activityPage(d, w, r, nil) }
}

// ProjectActivity is Activity fixed to one project: GET /p/{key}/activity.
func ProjectActivity(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		activityPage(d, w, r, &p)
	}
}

// ActivityNew is #feed-new: GET /activity/new, the count of matching events
// newer than since.
func ActivityNew(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { activityNew(d, w, r, nil) }
}

// ProjectActivityNew is ActivityNew for one project.
func ProjectActivityNew(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		activityNew(d, w, r, &p)
	}
}

// activityAsked reads the filters from the address; on a project's page the
// project is the page's.
func activityAsked(r *http.Request, p *gen.Project) (eventsAsked, url.Values) {
	q := r.URL.Query()
	a := eventsAsked{Project: strings.TrimSpace(q.Get("project")), Who: strings.TrimSpace(q.Get("who")),
		Ticket: strings.TrimSpace(q.Get("ticket")), From: strings.TrimSpace(q.Get("from")), To: strings.TrimSpace(q.Get("to"))}
	a.Kinds = splitKinds(q["kind"])
	if p != nil {
		a.Project = p.Key
	}
	shown := url.Values{}
	set := func(k, v string) {
		if v != "" {
			shown.Set(k, v)
		}
	}
	if p == nil {
		set("project", a.Project)
	}
	set("who", a.Who)
	set("ticket", a.Ticket)
	set("from", a.From)
	set("to", a.To)
	if len(a.Kinds) > 0 {
		shown["kind"] = a.Kinds
	}
	if q.Get("order") == "oldest" {
		shown.Set("order", "oldest")
	}
	return a, shown
}

func activityBar(r *http.Request, d Deps, p *gen.Project, shown url.Values) (templates.ActivityBar, error) {
	b := templates.ActivityBar{Base: "/activity", Q: shown}
	if p != nil {
		b.Base, b.Fixed = "/p/"+p.Key+"/activity", true
		return b, nil
	}
	return b, nil
}

// fillMenus reads what the Project and Who menus offer.
func fillMenus(r *http.Request, d Deps, b *templates.ActivityBar) error {
	if !b.Fixed {
		ps, err := d.R.ListProjects(r.Context())
		if err != nil {
			return err
		}
		for _, p := range ps {
			if !p.ArchivedAt.Valid {
				b.Projects = append(b.Projects, templates.ActivityOption{Value: p.Key, Label: p.Key})
			}
		}
		slices.SortFunc(b.Projects, func(a, c templates.ActivityOption) int { return strings.Compare(a.Value, c.Value) })
	}
	as, err := d.R.ListActors(r.Context())
	if err != nil {
		return err
	}
	for _, a := range as {
		if a.Kind == "agent" {
			b.Agents = append(b.Agents, templates.ActivityOption{Value: "agent:" + a.Name, Label: a.Name})
		}
	}
	return nil
}

func activityPage(d Deps, w http.ResponseWriter, r *http.Request, p *gen.Project) {
	ctx := r.Context()
	asked, shown := activityAsked(r, p)
	bar, _ := activityBar(r, d, p, shown)
	if err := fillMenus(r, d, &bar); err != nil {
		serverError(w, r, d, err)
		return
	}
	res, err := resolveEvents(ctx, d, asked)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	bar.TicketLabel = res.Ticket
	oldest := shown.Get("order") == "oldest"
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if before > 0 {
		after = 0
	}
	v := templates.ActivityView{Bar: bar, Project: p, Self: bar.Plain(),
		Live: before <= 0 && after <= 0 && !oldest, Filtered: bar.Active() || before > 0 || after > 0}
	if res.Overrode {
		v.Note = "Showing " + res.Ticket + "'s whole history, from every project."
	}
	for _, pr := range res.Problems {
		clear := bar.Without(pr.Field)
		switch {
		case pr.Field == "kind":
			clear = bar.ToggleKind(pr.Value)
		case pr.Message == "From is after To.":
			clear = bar.Without("from", "to")
		}
		v.Notices = append(v.Notices, templates.ActivityNotice{Text: pr.Message, Clear: clear})
	}
	if len(v.Notices) > 0 {
		render(w, r, d, http.StatusOK, templates.ActivityPage(v))
		return
	}
	f := res.Filter
	f.Limit, f.Oldest, f.Before, f.After = activityLimit, oldest, max(before, 0), max(after, 0)
	rows, more, err := appdb.ListEventsFiltered(ctx, d.RDB, f)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	v.Events, err = eventViews(ctx, d, rows, oldest)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	if len(rows) > 0 {
		lo, hi := rows[0].Seq, rows[0].Seq
		for _, e := range rows {
			lo, hi = min(lo, e.Seq), max(hi, e.Seq)
		}
		older, newer := false, false
		switch {
		case before > 0:
			older, newer = more, true
		case after > 0:
			older, newer = true, more
		case oldest:
			newer = more
		default:
			older = more
		}
		if older {
			v.Older = bar.Page("before", lo)
		}
		if newer {
			v.Newer = bar.Page("after", hi)
		}
	}
	render(w, r, d, http.StatusOK, templates.ActivityPage(v))
}

// eventViews turns rows into feed rows: times, who, where it came from, the
// link targets, and the work log folded within the page.
func eventViews(ctx context.Context, d Deps, rows []appdb.EventRow, oldest bool) ([]templates.EventView, error) {
	views, err := rawEventViews(ctx, d, rows)
	if err != nil {
		return nil, err
	}
	// The fold keeps a run's newest line, so it reads newest first.
	if oldest {
		slices.Reverse(views)
	}
	views = templates.FoldWorkLog(views)
	if oldest {
		slices.Reverse(views)
	}
	return views, firstLines(ctx, d, views)
}

// rawEventViews is one view per row, link targets resolved and nothing
// folded: Activity folds the work log, Live's stream folds its own way.
func rawEventViews(ctx context.Context, d Deps, rows []appdb.EventRow) ([]templates.EventView, error) {
	now := d.Now()
	views := make([]templates.EventView, len(rows))
	for i, e := range rows {
		at, _ := timefmt.Parse(e.At)
		v := templates.EventView{
			Actor: e.ActorName, Kind: e.Kind, ProjectKey: e.ProjectKey, TicketTitle: e.TicketTitle,
			Payload: templates.ParsePayload(e.Payload), Ago: timefmt.Ago(at, now, nil), ActorID: e.ActorID,
			Seq: e.Seq, At: at, When: timefmt.Stamp(at, now), Second: timefmt.Second(at), ActorKind: e.ActorKind,
			Meta: templates.ParseMeta(e.Meta),
		}
		if e.TicketNumber > 0 {
			v.TicketKey = core.TicketKey{Project: e.TicketProjectKey, Number: e.TicketNumber}.String()
		}
		views[i] = v
	}
	if err := resolveLinkTargets(ctx, d, views); err != nil {
		return nil, err
	}
	return views, nil
}

// firstLines sets each folded entry's first line, one read for the page.
func firstLines(ctx context.Context, d Deps, views []templates.EventView) error {
	var ids []string
	for _, v := range views {
		for _, f := range v.Entries {
			if f.EntryID != "" {
				ids = append(ids, f.EntryID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := d.R.ListWorkLogByIDs(ctx, ids)
	if err != nil {
		return err
	}
	first := make(map[string]string, len(rows))
	for _, r := range rows {
		first[r.ID] = board.FirstLine(r.Body, workLogFirst)
	}
	for i := range views {
		for j := range views[i].Entries {
			views[i].Entries[j].First = first[views[i].Entries[j].EntryID]
		}
	}
	return nil
}

func activityNew(d Deps, w http.ResponseWriter, r *http.Request, p *gen.Project) {
	ctx := r.Context()
	asked, shown := activityAsked(r, p)
	bar, _ := activityBar(r, d, p, shown)
	since := r.URL.Query().Get("since")
	n, _ := strconv.ParseInt(since, 10, 64)
	text := ""
	res, err := resolveEvents(ctx, d, asked)
	if err != nil {
		serverError(w, r, d, err)
		return
	}
	if len(res.Problems) == 0 {
		f := res.Filter
		f.Limit, f.After = activityLimit, max(n, 0)
		if f.After == 0 {
			f.After = -1 // since=0 is every event, not "no bound"
		}
		rows, more, err := appdb.ListEventsFiltered(ctx, d.RDB, f)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		switch c := len(rows); {
		case more:
			text = "100+ new events · Show"
		case c == 1:
			text = "1 new event · Show"
		case c > 1:
			text = strconv.Itoa(c) + " new events · Show"
		}
	}
	renderPart(w, r, d, http.StatusOK, templates.FeedNew(bar, since, text, bar.Plain()))
}
