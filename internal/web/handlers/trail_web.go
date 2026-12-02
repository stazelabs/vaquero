package handlers

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// TrailPage is GET /p/{key}/trail (VAQ-345): the project's trail, oldest
// first, read as the API reads it (readTrail); ?kind=decided|called|assumed
// shows one kind alone (an unknown kind is all). An open assumption is its
// inbox card, confirmed or changed in place through the inbox's answer
// route, as the owner; each other decision links /decisions/{id}.
func TrailPage(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := projectFromURL(w, r, d)
		if !ok {
			return
		}
		ctx := r.Context()
		base := "/p/" + p.Key + "/trail"
		kind := r.URL.Query().Get("kind")
		if !slices.Contains(trailKinds, kind) {
			kind = ""
		}
		href := func(k string) string {
			if k == "" {
				return base
			}
			return base + "?" + url.Values{"kind": {k}}.Encode()
		}
		v := templates.TrailView{Project: p, Kind: kind, Self: href(kind)}
		v.Chips = append(v.Chips, templates.InboxChip{Label: "All", Href: base, On: kind == ""})
		for _, k := range []struct{ kind, label string }{{trailDecided, "Decided"}, {trailCalled, "Called"}, {trailAssumed, "Assumed"}} {
			v.Chips = append(v.Chips, templates.InboxChip{Label: k.label, Href: href(k.kind), On: kind == k.kind})
		}
		entries, err := readTrail(ctx, d, p, kind, trailLimit)
		if err != nil {
			serverError(w, r, d, err)
			return
		}
		var open []string
		for _, e := range entries {
			if e.Kind == trailAssumed {
				open = append(open, e.Decision)
			}
		}
		cards := map[string]*templates.DecisionCardView{}
		if len(open) > 0 {
			decs, err := d.R.ListDecisionsByIDs(ctx, open)
			if err != nil {
				serverError(w, r, d, err)
				return
			}
			cs, err := decisionCards(ctx, d, decs, v.Self)
			if err != nil {
				serverError(w, r, d, err)
				return
			}
			for i := range cs {
				cards[cs[i].ID] = &cs[i]
			}
		}
		now := d.Now()
		for _, e := range entries {
			at, _ := timefmt.Parse(e.At)
			ev := templates.TrailEntryView{ID: e.Decision, Kind: e.Kind, Ago: timefmt.Ago(at, now, nil), Card: cards[e.Decision]}
			if e.Kind == trailBrief {
				n := strconv.FormatInt(e.Revision, 10)
				ev.ID, ev.Label, ev.Title = "brief-"+n, "Brief", "Revision "+n+" of the brief"
				ev.Href, ev.Who = "/p/"+p.Key+"/brief?revision="+n, "By "+e.By
			} else {
				trailDecision(&ev, e)
			}
			v.Entries = append(v.Entries, ev)
		}
		render(w, r, d, http.StatusOK, templates.TrailPage(v))
	}
}

// trailDecision fills ev from a decision's entry: its label, the question's
// first line, the answer and who gave it, and where it was found or
// written.
func trailDecision(ev *templates.TrailEntryView, e api.TrailEntry) {
	ev.Title, ev.Href, ev.Answer = firstLine(e.Question), "/decisions/"+e.Decision, e.Answer
	for _, k := range e.Tickets {
		ev.Tickets = append(ev.Tickets, templates.TicketRef{Key: k})
	}
	switch {
	case e.Kind == trailAssumed:
		ev.Label, ev.Who = "Assumed", "Assumed by "+e.AskedBy
		if e.Source != "" {
			ev.Source = "Written in " + e.Source
		}
	case e.Kind == trailCalled:
		ev.Label, ev.Who = "Called", "Called by "+e.AskedBy
	case e.Basis == core.BasisFound:
		ev.Label, ev.Who, ev.Source = "Found", "Recorded by "+e.AskedBy, "Found in "+e.Source
	default:
		ev.Label, ev.Who = "Decided", "Answered by "+e.AnsweredBy
		if e.Basis == core.BasisAssumed { // an assumption confirmed or changed
			ev.Who = "Assumed by " + e.AskedBy + ", answered by " + e.AnsweredBy
			if e.Answer == core.ConfirmLabel {
				ev.Answer = "Confirmed"
			}
		}
		if e.RelayedBy != "" {
			ev.Who += ", relayed by " + e.RelayedBy
		}
	}
}
