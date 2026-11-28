package handlers_test

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

var workThisRe = regexp.MustCompile(`(?s)<section id="work-this"[^>]*>(.*?)</section>`)

// workThisPart is the ticket page's Work this row, "" when there is none.
func workThisPart(t *testing.T, page string) string {
	t.Helper()
	m := workThisRe.FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return m[1]
}

// TestTicketPageWorkThis: the ticket page offers the line to paste into a
// terminal session (VAQ-232), under the header and above the columns; a
// ticket a live session holds names the session instead.
func TestTicketPageWorkThis(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	planMe := ticket(t, e, p, core.TicketInput{Title: "Plan me"})                                       // VAQ-1
	ticket(t, e, p, core.TicketInput{Title: "In backlog", StatusID: statusID(t, e, "Backlog")})         // VAQ-2
	built := ticket(t, e, p, core.TicketInput{Title: "Being built"})                                    // VAQ-3
	waited := ticket(t, e, p, core.TicketInput{Title: "Asked about"})                                   // VAQ-4
	ticket(t, e, p, core.TicketInput{Title: "Left half done", StatusID: statusID(t, e, "In progress")}) // VAQ-5
	workflowOn(t, e)
	c := e.Client()

	page := c.Get("/t/VAQ-1").Body
	row := workThisPart(t, page)
	contains(t, row, "Work this in your terminal", `<code data-work-line`, ">/mcp__vaquero__plan VAQ-1</code>",
		"data-copy", ">Copy<", "vaquero workflow plan --ticket VAQ-1")
	if strings.Index(page, `id="work-this"`) > strings.Index(page, "Description</h2>") {
		t.Error("Work this isn't above the columns")
	}
	lacks(t, row, "style=")

	// Backlog: nothing to do here.
	if row := workThisPart(t, c.Get("/t/VAQ-2").Body); strings.Contains(row, "Work this in your terminal") {
		t.Errorf("backlog ticket offers a line:\n%s", row)
	}
	// In progress with no claim: continue it, with no command line.
	row = workThisPart(t, c.Get("/t/VAQ-5").Body)
	contains(t, row, "Claim VAQ-5 with claim_ticket and continue it.")
	lacks(t, row, "vaquero workflow")

	// Approved: work it.
	approvePlan(t, e, planMe.ID)
	row = workThisPart(t, c.Get("/t/VAQ-1").Body)
	contains(t, row, "Claim VAQ-1 with claim_ticket and work it.")
	lacks(t, row, "vaquero workflow", "/mcp__vaquero__")

	// A live session claiming it: its name, branch and age, linking its
	// Focus block.
	s := sessionAs(t, e, "claude-2", core.SessionInput{Branch: "work-this"})
	claimIn(t, e, s, built)
	for range 22 { // a minute at a time, so the session stays live
		*at = at.Add(time.Minute)
		nowTouch(t, e, s, core.SessionState{Active: true})
	}
	row = workThisPart(t, c.Get("/t/VAQ-3").Body)
	contains(t, row, `href="/p/VAQ#session-claude-2"`, "claude-2", "is working on this", "work-this", "22m")
	lacks(t, row, "Work this in your terminal", "data-copy")

	// A live session waiting on a decision naming it.
	dec := sessionAs(t, e, "dec", core.SessionInput{})
	q, err := e.Deps.Core.AskDecision(bg, dec.ActorID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{waited.ID},
		Kind: core.DecisionQuestion, Question: "Which way?", Options: []core.Option{{Label: "Left"}, {Label: "Right"}}})
	if err != nil {
		t.Fatal(err)
	}
	waitDec, ids := core.WaitingDecision, []string{q.ID}
	nowTouch(t, e, dec, core.SessionState{Waiting: &waitDec, WaitingOn: &ids})
	row = workThisPart(t, c.Get("/t/VAQ-4").Body)
	contains(t, row, `href="/p/VAQ#session-dec"`, "is waiting on you")

	// The session ends while its lease runs on: the claim note.
	if err := e.Deps.Core.EndSession(bg, s.ActorID, s.ID); err != nil {
		t.Fatal(err)
	}
	row = workThisPart(t, c.Get("/t/VAQ-3").Body)
	contains(t, row, "Claimed by claude-2 until")
	lacks(t, row, "is working on this", "data-copy")
}

// epicWorld is a workflow-on project whose epic VAQ-1 (in Backlog) was
// approved and has since changed, so its child VAQ-2 (a todo, assigned to
// childAssignee when given) reads "Its epic changed since approval" and
// the plan queue lists VAQ-1.
func epicWorld(t *testing.T, e *webtest.Env, n int, childAssignee string) []gen.Ticket {
	t.Helper()
	p := mustProject(t, e)
	var out []gen.Ticket
	for i := range n {
		epic := ticket(t, e, p, core.TicketInput{Title: "Epic " + strconv.Itoa(i), StatusID: statusID(t, e, "Backlog")})
		child := ticket(t, e, p, core.TicketInput{Title: "Child " + strconv.Itoa(i), ParentID: epic.ID, AssigneeID: childAssignee})
		approvePlan(t, e, epic.ID)
		body := "the epic changed"
		if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, epic.ID, core.TicketPatch{Body: &body}, 0); err != nil {
			t.Fatal(err)
		}
		out = append(out, epic, child)
	}
	return out
}

// TestTicketPageWorkThisPlansOnlyTheQueue: Plan it is offered exactly when
// the needs-a-plan queue would list the target. An epic already waiting on
// the owner (an open plan approval or question), assigned, claimed or done
// is left out, so its child offers nothing; a cancelled epic covers
// nothing, so the child is planned on its own.
func TestTicketPageWorkThisPlansOnlyTheQueue(t *testing.T) {
	for _, c := range []struct {
		name string
		shut func(t *testing.T, e *webtest.Env, epic gen.Ticket)
		want string // the plan line, "" for none
	}{
		{"open", func(*testing.T, *webtest.Env, gen.Ticket) {}, "/mcp__vaquero__plan VAQ-1"},
		{"open plan approval", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			ask(t, e, e.Deps.Actor.ID, core.DecisionInput{ProjectID: epic.ProjectID, TicketIDs: []string{epic.ID}, Kind: core.DecisionApproval,
				Subject: "plan", Question: "Approve?"})
		}, ""},
		{"open question", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			ask(t, e, e.Deps.Actor.ID, core.DecisionInput{ProjectID: epic.ProjectID, TicketIDs: []string{epic.ID}, Kind: core.DecisionQuestion,
				Question: "Which?", Options: []core.Option{{Label: "A"}, {Label: "B"}}})
		}, ""},
		{"assigned", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			patch(t, e, epic, core.TicketPatch{AssigneeID: &e.Deps.Actor.ID})
		}, ""},
		{"claimed", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			ag, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "builder")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Deps.Core.Claim(bg, ag.ID, epic.ID, 15*time.Minute); err != nil {
				t.Fatal(err)
			}
		}, ""},
		{"done", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			done := statusID(t, e, "Done")
			patch(t, e, epic, core.TicketPatch{StatusID: &done})
		}, ""},
		{"cancelled", func(t *testing.T, e *webtest.Env, epic gen.Ticket) {
			cancelled := statusID(t, e, "Cancelled")
			patch(t, e, epic, core.TicketPatch{StatusID: &cancelled})
		}, "/mcp__vaquero__plan VAQ-2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := webtest.New(t)
			project(t, e)
			workflowOn(t, e)
			tks := epicWorld(t, e, 1, "")
			c.shut(t, e, tks[0])
			row := workThisPart(t, e.Client().Get("/t/VAQ-2").Body)
			if c.want == "" {
				lacks(t, row, "Work this in your terminal", "/mcp__vaquero__plan", "vaquero workflow plan")
			} else {
				contains(t, row, ">"+c.want+"</code>")
			}
			// The queue agrees.
			var got []api.TicketSummary
			decode(t, e.Client().API("GET", "/api/v1/ready?work=plan", e.Token(t), nil).Body, &got)
			listed := ""
			if len(got) == 1 {
				listed = "/mcp__vaquero__plan " + got[0].Key
			}
			if listed != c.want {
				t.Fatalf("the queue lists %+v, the page offers %q", got, c.want)
			}
		})
	}
}

// Focus reads every Next card's plan target in one ListPlanTargets read.
func TestFocusWorkThisPlanTargetsInOneRead(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	workflowOn(t, e)
	epicWorld(t, e, 3, e.Deps.Actor.ID) // the children are the owner's, so Mine puts them in Next
	counter := &navCountingDB{DBTX: e.DB.R, name: "ListPlanTargets"}
	e.Deps.R = gen.New(counter)
	e.Rebuild()
	page := e.Client().Get("/p/VAQ?mine=1").Body
	// The children are assigned, so each is planned on its epic.
	contains(t, page, ">/mcp__vaquero__plan VAQ-1</code>", ">/mcp__vaquero__plan VAQ-3</code>", ">/mcp__vaquero__plan VAQ-5</code>")
	if counter.n != 1 {
		t.Fatalf("ListPlanTargets ran %d times, want 1", counter.n)
	}
}

func patch(t *testing.T, e *webtest.Env, tk gen.Ticket, p core.TicketPatch) {
	t.Helper()
	if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, tk.ID, p, 0); err != nil {
		t.Fatal(err)
	}
}

// TestFocusNextWorkThis: each Next row carries the line, hidden until the
// row is hovered or holds focus (classes, never style=), and the row still
// opens the ticket.
func TestFocusNextWorkThis(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Ready one"}) // VAQ-1
	page := e.Client().Get("/p/VAQ").Body
	li := regexp.MustCompile(`(?s)<li data-card="VAQ-1"[^>]*>(.*?)</li>`).FindStringSubmatch(page)
	if li == nil {
		t.Fatalf("no Next row:\n%s", page)
	}
	contains(t, li[1], `href="/t/VAQ-1"`, "data-work-this", "Claim VAQ-1 with claim_ticket and work it.", "data-copy",
		"hidden", "group-hover:flex", "group-focus-within:flex")
	lacks(t, li[1], "style=")
	contains(t, li[0], "group")
}
