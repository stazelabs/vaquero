package handlers_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The needs-a-plan queue (VAQ-222): work=plan lists what to plan, keyed by
// where to ask, oldest change first.
func TestPlanQueue(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	workflowOn(t, e)
	c, tok := e.Client(), e.Token(t)
	p := mustProject(t, e)
	by := e.Deps.Actor.ID

	ticket(t, e, p, core.TicketInput{Title: "Plain"})                    // VAQ-1: listed
	approved := ticket(t, e, p, core.TicketInput{Title: "Approved"})     // ready, not listed
	asked := ticket(t, e, p, core.TicketInput{Title: "Asked"})           // open plan approval
	questioned := ticket(t, e, p, core.TicketInput{Title: "Questioned"}) // open question
	claimed := ticket(t, e, p, core.TicketInput{Title: "Claimed"})       // claimed
	epic := ticket(t, e, p, core.TicketInput{Title: "Epic", StatusID: statusID(t, e, "Backlog")})
	ticket(t, e, p, core.TicketInput{Title: "Child one", ParentID: epic.ID})
	ticket(t, e, p, core.TicketInput{Title: "Child two", ParentID: epic.ID})
	stale := ticket(t, e, p, core.TicketInput{Title: "Stale"})

	approvePlan(t, e, approved.ID)
	approvePlan(t, e, epic.ID)
	ebody := "the epic changed"
	if _, err := e.Deps.Core.PatchTicket(bg, by, epic.ID, core.TicketPatch{Body: &ebody}, 0); err != nil {
		t.Fatal(err)
	}
	approvePlan(t, e, stale.ID)
	body := "changed"
	if _, err := e.Deps.Core.PatchTicket(bg, by, stale.ID, core.TicketPatch{Body: &body}, 0); err != nil {
		t.Fatal(err)
	}
	for _, in := range []core.DecisionInput{
		{ProjectID: p.ID, TicketIDs: []string{asked.ID}, Kind: core.DecisionApproval, Subject: "plan", Question: "Approve?"},
		{ProjectID: p.ID, TicketIDs: []string{questioned.ID}, Kind: core.DecisionQuestion, Question: "Which?",
			Options: []core.Option{{Label: "A"}, {Label: "B"}}},
	} {
		if _, err := e.Deps.Core.AskDecision(bg, by, in); err != nil {
			t.Fatal(err)
		}
	}
	ag, err := e.Deps.Core.EnsureAgent(bg, by, "builder")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.Claim(bg, ag.ID, claimed.ID, 15*time.Minute); err != nil {
		t.Fatal(err)
	}

	// A workflow-off project's todo is never listed.
	off, err := e.Deps.Core.CreateProject(bg, by, core.ProjectInput{Key: "OFF", Name: "Off"})
	if err != nil {
		t.Fatal(err)
	}
	ticket(t, e, off, core.TicketInput{Title: "Off todo"})

	var got []api.TicketSummary
	decode(t, c.API("GET", "/api/v1/ready?work=plan", tok, nil).Body, &got)
	keys := []string{}
	for _, s := range got {
		keys = append(keys, s.Key)
	}
	if len(got) != 3 {
		t.Fatalf("%v", keys)
	}
	if got[0].Key != "VAQ-1" || got[1].Key != "VAQ-6" || got[2].Key != "VAQ-9" {
		t.Fatalf("%v", keys)
	}
	if got[1].Status != "Backlog" || got[2].Readiness == nil || got[2].Readiness.Reasons[0] != "Changed since approval: the description. Ask again." {
		t.Fatalf("%+v", got)
	}
	// work=build is the default answer.
	var build []api.TicketSummary
	decode(t, c.API("GET", "/api/v1/ready?work=build&project=VAQ", tok, nil).Body, &build)
	if len(build) != 1 || build[0].Key != "VAQ-2" {
		t.Fatalf("%+v", build)
	}
	// Limit and project.
	decode(t, c.API("GET", "/api/v1/ready?work=plan&limit=1&project=vaq", tok, nil).Body, &got)
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	decode(t, c.API("GET", "/api/v1/ready?work=plan&project=OFF", tok, nil).Body, &got)
	if len(got) != 0 {
		t.Fatalf("workflow off: %+v", got)
	}
	r := c.API("GET", "/api/v1/ready?work=bogus", tok, nil)
	if r.Status != 422 || !strings.Contains(r.Body, "Use build or plan.") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

// "Can't check its files" is never planning work, even when the repository
// settings changed and its action is ask_again; a changed file is.
func TestPlanQueueLeavesOutUncheckedFiles(t *testing.T) {
	e, c, tok, repo, _ := pinnedWorld(t)
	workflowOn(t, e)
	var got []api.TicketSummary
	decode(t, c.API("GET", "/api/v1/ready?work=plan", tok, nil).Body, &got)
	if has(got, "VAQ-4") {
		t.Fatalf("approved: %+v", got)
	}
	repo.WriteCommit("docs/a.md", "# A\n\nTwo.\n", "change a")
	decode(t, c.API("GET", "/api/v1/ready?work=plan", tok, nil).Body, &got)
	if !has(got, "VAQ-4") {
		t.Fatalf("changed file: %+v", got)
	}
	e.Deps.Git, e.Deps.Core.Git = nil, nil
	e.Rebuild()
	decode(t, c.API("GET", "/api/v1/ready?work=plan", tok, nil).Body, &got)
	if has(got, "VAQ-4") {
		t.Fatalf("no git: %+v", got)
	}
}

func has(ts []api.TicketSummary, key string) bool {
	for _, s := range ts {
		if s.Key == key {
			return true
		}
	}
	return false
}
