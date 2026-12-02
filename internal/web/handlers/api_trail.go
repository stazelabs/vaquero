package handlers

import (
	"cmp"
	"context"
	"net/http"
	"slices"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/units"
)

// Trail kinds (VAQ-345): the three a decision on the trail is, and a
// revision of the brief.
const (
	trailDecided = "decided"
	trailCalled  = "called"
	trailAssumed = "assumed"
	trailBrief   = "brief"
)

// trailKinds are the kinds ?kind= takes.
var trailKinds = []string{trailDecided, trailCalled, trailAssumed}

// trailLimit is how many entries a trail reads at most, its newest.
const trailLimit = 500

// readTrail is p's trail, oldest first, so it reads as a story: its
// decisions of kind (all for ""), and with no kind the brief's revisions
// too, the newest lim entries in all. Three reads however many entries:
// the decisions, the brief's revisions and the tickets the decisions name.
func readTrail(ctx context.Context, d Deps, p gen.Project, kind string, lim int64) ([]api.TrailEntry, error) {
	arg := gen.ListTrailDecisionsParams{ProjectID: p.ID, Lim: lim}
	if kind != "" {
		arg.Kind = kind
	}
	decs, err := d.R.ListTrailDecisions(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := make([]api.TrailEntry, 0, len(decs))
	ids := make([]string, len(decs))
	at := map[string]int{}
	for i, dec := range decs {
		ids[i] = dec.ID
		e := api.TrailEntry{
			Kind: dec.TrailKind, At: dec.At, Decision: dec.ID, DecisionKind: dec.Kind, Subject: dec.Subject,
			Question: dec.Question, Basis: dec.Basis, Source: dec.Source,
			AskedBy: dec.AskedByName, AnsweredBy: dec.AnsweredByName, RelayedBy: dec.RelayedByName,
		}
		if dec.TrailKind != trailAssumed {
			e.Answer = dec.Answer
		}
		at[dec.ID] = i
		out = append(out, e)
	}
	if len(ids) > 0 {
		keys, err := d.R.ListDecisionTicketKeys(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, k := range keys {
			e := &out[at[k.DecisionID]]
			e.Tickets = append(e.Tickets, core.TicketKey{Project: k.ProjectKey, Number: k.Number}.String())
		}
	}
	if kind == "" {
		revs, err := d.R.ListTrailBriefRevisions(ctx, gen.ListTrailBriefRevisionsParams{ProjectID: p.ID, Lim: lim})
		if err != nil {
			return nil, err
		}
		for _, r := range revs {
			out = append(out, api.TrailEntry{Kind: trailBrief, At: r.At, Revision: r.Revision, By: r.ActorName})
		}
	}
	// Newest first, cut to lim, then turned to read oldest first. A
	// decision and a revision at the same instant keep their read order.
	slices.SortStableFunc(out, func(a, b api.TrailEntry) int { return cmp.Compare(b.At, a.At) })
	out = out[:min(len(out), int(lim))]
	slices.Reverse(out)
	return out, nil
}

// APITrail is GET /api/v1/projects/{key}/trail (VAQ-345): the project's
// trail, oldest first; ?kind=decided|called|assumed shows one kind alone
// (brief revisions only with none). ?limit= keeps the newest entries, 500
// at most and by default.
func APITrail(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := apiProject(w, r, d)
		if !ok {
			return
		}
		kind := r.URL.Query().Get("kind")
		if kind != "" && !slices.Contains(trailKinds, kind) {
			msg := "No kind " + units.Clip(kind, 80) + ". Use " + orList(trailKinds) + "."
			f := api.Fail(http.StatusUnprocessableEntity, "invalid", msg)
			f.Fields = map[string]string{"kind": msg}
			api.WriteFailure(w, f)
			return
		}
		out, err := readTrail(r.Context(), d, p, kind, limitParam(r, trailLimit, trailLimit))
		if err != nil {
			apiFail(w, r, d, api.Internal(), err)
			return
		}
		api.WriteJSON(w, http.StatusOK, out)
	}
}
