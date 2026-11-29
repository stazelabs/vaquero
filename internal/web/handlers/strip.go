package handlers

import (
	"context"
	"net/http"
	"strconv"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// stripFor is the lifecycle strip (VAQ-174) under the ticket's field bar,
// or nil when there is none: with the workflow on it has the Spec and Plan
// cells; the git cells (drawn as placeholders here, filled by the Commits
// request, ruling V-R16) show whenever the project has a repository git can
// read. It runs no git itself. rv and rd are ticketReadiness's answers.
func stripFor(r *http.Request, d Deps, t gen.Ticket, p gen.Project, key string, refs []gen.TicketRef, planRev int64, rv *templates.ReadinessView, rd *readiness.Readiness) (*templates.StripView, error) {
	s := &templates.StripView{Key: key, Git: p.RepoPath != "" && gitMissing(d) == ""}
	if p.Workflow == 1 {
		s.Spec = specCell(p, refs)
		cell, goID, err := planCell(r.Context(), d, t, planRev, rd)
		if err != nil {
			return nil, err
		}
		s.Plan, s.GoID, s.Readiness = cell, goID, rv
	} else if !s.Git {
		return nil, nil
	}
	s.Resolve()
	return s, nil
}

// specCell names the first spec, requirement or design file the ticket
// references, with "+n" for the others; nil for none. It needs no git.
func specCell(p gen.Project, refs []gen.TicketRef) *templates.StripCell {
	var c *templates.StripCell
	n := 0
	for _, x := range refs {
		if x.Kind != "spec" && x.Kind != "requirement" && x.Kind != "design" {
			continue
		}
		row := refRow(p, x)
		if row.External {
			continue
		}
		if n++; n == 1 {
			c = &templates.StripCell{Value: x.Target, Href: row.Href, Stage: "done"}
		}
	}
	if n > 1 {
		c.Value += " +" + strconv.Itoa(n-1)
	}
	return c
}

// planCell is the Plan cell: the plan's revision and whether it is
// approved, held, or not; a covered sub-ticket names its epic's plan
// (V-R15). A todo reads its state from readiness (rd); any other status
// from its latest answered approval. goID is the held approval to press Go
// on.
func planCell(ctx context.Context, d Deps, t gen.Ticket, planRev int64, rd *readiness.Readiness) (*templates.StripCell, string, error) {
	subj, rev, prefix, href := t.ID, planRev, "", "#plan"
	if planRev == 0 {
		href = "#plan-tab"
	}
	answers, err := d.R.ListPlanApprovalAnswers(ctx, []string{t.ID})
	if err != nil {
		return nil, "", err
	}
	if planRev == 0 && len(answers) == 0 {
		epic, erev, eans, err := coveringPlan(ctx, d, t)
		if err != nil {
			return nil, "", err
		}
		if epic == "" {
			return &templates.StripCell{Value: "No plan", Href: href, Stage: "open"}, "", nil
		}
		subj, rev, prefix, href, answers = epic, erev, epic+" ", "/t/"+epic+"#plan", eans
	}
	var ans *gen.ListPlanApprovalAnswersRow
	if len(answers) > 0 {
		ans = &answers[0]
	}
	approved, held, goID := false, false, ""
	switch {
	case rd != nil:
		held = rd.Action == readiness.ActionGo
		approved, goID = rd.Ready || held, rd.DecisionID
	case ans != nil && ans.Approved:
		approved = true
		if subj == t.ID {
			approved = ans.RequirementHash == core.RequirementHash(t.Title, t.Body) && ans.PlanRevision == planRev
		}
		held, goID = approved && ans.Held == 1, ans.DecisionID
	}
	text := "not approved"
	unchecked := rd != nil && rd.FilesUnchecked()
	switch {
	case unchecked:
		text, goID = "approved, files unchecked", ""
	case approved && held:
		text = "approved, on hold"
	case approved:
		text = "approved"
	default:
		goID = ""
	}
	if rev > 0 {
		text = "rev " + strconv.FormatInt(rev, 10) + " · " + text
	}
	c := &templates.StripCell{Value: prefix + text, Href: href, Stage: "open"}
	if approved && !held && !unchecked {
		c.Stage = "done"
	}
	return c, goID, nil
}

// coveringPlan is the nearest ancestor of t with a plan or an answered plan
// approval, by key, with its plan revision and answers; "" when there is
// none or a cancelled ticket is on the way (it covers nothing).
func coveringPlan(ctx context.Context, d Deps, t gen.Ticket) (string, int64, []gen.ListPlanApprovalAnswersRow, error) {
	parent := t.ParentID
	for range readiness.MaxDepth {
		if !parent.Valid {
			return "", 0, nil, nil
		}
		rows, err := d.R.ListReadinessTickets(ctx, []string{parent.String})
		if err != nil || len(rows) == 0 {
			return "", 0, nil, err
		}
		a := rows[0]
		if a.StatusCategory == "cancelled" {
			return "", 0, nil, nil
		}
		plans, err := d.R.ListPlanRevisionsForTickets(ctx, []string{a.ID})
		if err != nil {
			return "", 0, nil, err
		}
		answers, err := d.R.ListPlanApprovalAnswers(ctx, []string{a.ID})
		if err != nil {
			return "", 0, nil, err
		}
		if len(plans) > 0 || len(answers) > 0 {
			var rev int64
			if len(plans) > 0 {
				rev = plans[0].Revision
			}
			return core.TicketKey{Project: a.ProjectKey, Number: a.Number}.String(), rev, answers, nil
		}
		parent = a.ParentID
	}
	return "", 0, nil, nil
}
