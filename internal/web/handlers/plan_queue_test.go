package handlers_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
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

// planKeys is the plan queue's keys.
func planKeys(t *testing.T, c *webtest.Client, tok string) []string {
	t.Helper()
	var got []api.TicketSummary
	decode(t, c.API("GET", "/api/v1/ready?work=plan", tok, nil).Body, &got)
	keys := []string{}
	for _, s := range got {
		keys = append(keys, s.Key)
	}
	return keys
}

// VAQ-240: an entry keyed by the epic (its child reads "Its epic changed")
// is left out when the epic itself is assigned, claimed, or named by an
// open plan approval or question.
func TestPlanQueueEpicExclusions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		exclude func(t *testing.T, e *webtest.Env, epic gen.Ticket)
	}{
		{"assigned", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			by := e.Deps.Actor.ID
			if _, err := e.Deps.Core.PatchTicket(bg, by, epic.ID, core.TicketPatch{AssigneeID: &by}, 0); err != nil {
				t.Fatal(err)
			}
		}},
		{"claimed", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			ag, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "builder")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Deps.Core.Claim(bg, ag.ID, epic.ID, 15*time.Minute); err != nil {
				t.Fatal(err)
			}
		}},
		{"open plan approval", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			if _, err := e.Deps.Core.AskDecision(bg, e.Deps.Actor.ID, core.DecisionInput{ProjectID: epic.ProjectID,
				TicketIDs: []string{epic.ID}, Kind: core.DecisionApproval, Subject: "plan", Question: "Approve again?"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"open question", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			if _, err := e.Deps.Core.AskDecision(bg, e.Deps.Actor.ID, core.DecisionInput{ProjectID: epic.ProjectID,
				TicketIDs: []string{epic.ID}, Kind: core.DecisionQuestion, Question: "Which?",
				Options: []core.Option{{Label: "A"}, {Label: "B"}}}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := webtest.New(t)
			p := project(t, e)
			workflowOn(t, e)
			c, tok := e.Client(), e.Token(t)
			epic := ticket(t, e, p, core.TicketInput{Title: "Epic", StatusID: statusID(t, e, "Backlog")}) // VAQ-1
			ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID})                          // VAQ-2
			approvePlan(t, e, epic.ID)
			body := "the epic changed"
			if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, epic.ID, core.TicketPatch{Body: &body}, 0); err != nil {
				t.Fatal(err)
			}
			if got := planKeys(t, c, tok); !slices.Equal(got, []string{"VAQ-1"}) {
				t.Fatalf("before: %v, want the epic", got)
			}
			tc.exclude(t, e, epic)
			if got := planKeys(t, c, tok); len(got) != 0 {
				t.Fatalf("%s: %v, want none", tc.name, got)
			}
		})
	}
}

// A todo assigned, or claimed and moved back to todo, is left out; once
// free again it is listed.
func TestPlanQueueLeavesOutTakenTodos(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	c, tok := e.Client(), e.Token(t)
	by := e.Deps.Actor.ID
	assigned := ticket(t, e, p, core.TicketInput{Title: "Assigned", AssigneeID: by}) // VAQ-1
	claimed := ticket(t, e, p, core.TicketInput{Title: "Claimed"})                   // VAQ-2
	ag, err := e.Deps.Core.EnsureAgent(bg, by, "builder")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.Claim(bg, ag.ID, claimed.ID, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.MoveTicket(bg, by, claimed.ID, statusID(t, e, "Todo"), "", ""); err != nil {
		t.Fatal(err)
	}
	if got := planKeys(t, c, tok); len(got) != 0 {
		t.Fatalf("taken: %v, want none", got)
	}
	none := ""
	if _, err := e.Deps.Core.PatchTicket(bg, by, assigned.ID, core.TicketPatch{AssigneeID: &none}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.Release(bg, ag.ID, claimed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.PatchTicket(bg, by, claimed.ID, core.TicketPatch{AssigneeID: &none}, 0); err != nil {
		t.Fatal(err)
	}
	if got := planKeys(t, c, tok); !slices.Equal(got, []string{"VAQ-1", "VAQ-2"}) {
		t.Fatalf("free again: %v, want both", got)
	}
}

// A held approval (press Go, not plan) and a repo setting changed since
// approval (ask_again, but "Can't check its files") are left out.
func TestPlanQueueLeavesOutHeldAndRepoChanged(t *testing.T) {
	e, c, tok, _, _ := pinnedWorld(t) // VAQ-4 approved with docs/a.md pinned
	workflowOn(t, e)
	p := mustProject(t, e)
	held := ticket(t, e, p, core.TicketInput{Title: "Held"}) // VAQ-5
	d, err := e.Deps.Core.AskDecision(bg, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID,
		TicketIDs: []string{held.ID}, Kind: core.DecisionApproval, Subject: "plan", Question: "Approve?"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, d.ID, core.Answer{Option: core.ApproveLabel, Hold: true}); err != nil {
		t.Fatal(err)
	}
	clone := gittest.Repo(t)
	clone.WriteCommit("docs/a.md", "# A\n\nOne.\n", "a")
	dir := clone.Dir
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"VAQ-4": "ask_again", "VAQ-5": "go"} {
		var tk api.Ticket
		decode(t, c.API("GET", "/api/v1/tickets/"+key, tok, nil).Body, &tk)
		if tk.Readiness == nil || tk.Readiness.Action != want {
			t.Fatalf("%s readiness %+v, want %s", key, tk.Readiness, want)
		}
	}
	got := planKeys(t, c, tok)
	if slices.Contains(got, "VAQ-4") || slices.Contains(got, "VAQ-5") {
		t.Fatalf("%v, want neither VAQ-4 nor VAQ-5", got)
	}
}

// Ruling S-R3 (VAQ-239): the ready queue leaves out a ticket whose epic
// has an open blocker, and lists it once the blocker is done.
func TestReadyLeavesOutTicketsUnderABlockedEpic(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c, tok := e.Client(), e.Token(t)
	epic := ticket(t, e, p, core.TicketInput{Title: "Epic"})             // VAQ-1
	ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID}) // VAQ-2
	blocker := ticket(t, e, p, core.TicketInput{Title: "Blocker"})       // VAQ-3
	if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, blocker.ID, "blocks", core.TicketKey{Project: "VAQ", Number: 1}); err != nil {
		t.Fatal(err)
	}
	keys := func() []string {
		var got []api.TicketSummary
		decode(t, c.API("GET", "/api/v1/ready?project=VAQ", tok, nil).Body, &got)
		out := []string{}
		for _, s := range got {
			out = append(out, s.Key)
		}
		return out
	}
	if got := keys(); !slices.Equal(got, []string{"VAQ-3"}) {
		t.Fatalf("blocked epic: %v", got)
	}
	if _, err := e.Deps.Core.MoveTicket(bg, e.Deps.Actor.ID, blocker.ID, statusID(t, e, "Done"), "", ""); err != nil {
		t.Fatal(err)
	}
	if got := keys(); !slices.Equal(got, []string{"VAQ-2"}) {
		t.Fatalf("blocker done: %v", got)
	}
}
