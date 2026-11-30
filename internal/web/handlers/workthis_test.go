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
	// In progress with no claim: continue it with the work prompt.
	row = workThisPart(t, c.Get("/t/VAQ-5").Body)
	contains(t, row, ">/mcp__vaquero__work VAQ-5</code>", "vaquero workflow work --ticket VAQ-5")
	lacks(t, row, "claim_ticket")

	// Approved: work it, with the work prompt and its command line.
	approvePlan(t, e, planMe.ID)
	row = workThisPart(t, c.Get("/t/VAQ-1").Body)
	contains(t, row, ">/mcp__vaquero__work VAQ-1</code>", "data-work-command", "vaquero workflow work --ticket VAQ-1")
	lacks(t, row, "claim_ticket", "/mcp__vaquero__plan")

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

// TestTicketPageWorkThisEpic: an epic gets Work it (V-R19) when it is a
// todo, unassigned and unclaimed, with open sub-tickets, nothing open
// blocking it, its ancestors or (from outside the epic) its sub-tickets,
// and with the workflow on its own readiness ready. The board's Ready
// never covers it.
func TestTicketPageWorkThisEpic(t *testing.T) {
	const line = ">/mcp__vaquero__work VAQ-1</code>"
	link := func(t *testing.T, e *webtest.Env, from gen.Ticket, to int64) {
		t.Helper()
		if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, from.ID, "blocks", core.TicketKey{Project: "VAQ", Number: to}); err != nil {
			t.Fatal(err)
		}
	}
	world := func(t *testing.T) (*webtest.Env, gen.Project, gen.Ticket, gen.Ticket, gen.Ticket) {
		e := webtest.New(t)
		p := project(t, e)
		epic := ticket(t, e, p, core.TicketInput{Title: "Epic"})                   // VAQ-1
		a := ticket(t, e, p, core.TicketInput{Title: "First", ParentID: epic.ID})  // VAQ-2
		b := ticket(t, e, p, core.TicketInput{Title: "Second", ParentID: epic.ID}) // VAQ-3
		return e, p, epic, a, b
	}
	for _, c := range []struct {
		name string
		set  func(t *testing.T, e *webtest.Env, p gen.Project, epic, a, b gen.Ticket)
		want bool
	}{
		{"workflow off, unblocked", func(*testing.T, *webtest.Env, gen.Project, gen.Ticket, gen.Ticket, gen.Ticket) {}, true},
		{"a sub-ticket blocked by its sibling", func(t *testing.T, e *webtest.Env, _ gen.Project, _, _, b gen.Ticket) {
			link(t, e, b, 2) // VAQ-3 blocks VAQ-2: built in order on the epic's branch
		}, true},
		{"a sub-ticket blocked from outside", func(t *testing.T, e *webtest.Env, p gen.Project, _, _, _ gen.Ticket) {
			out := ticket(t, e, p, core.TicketInput{Title: "Outside"}) // VAQ-4
			link(t, e, out, 2)
		}, false},
		{"the epic blocked", func(t *testing.T, e *webtest.Env, p gen.Project, _, _, _ gen.Ticket) {
			out := ticket(t, e, p, core.TicketInput{Title: "Outside"})
			link(t, e, out, 1)
		}, false},
		{"its parent blocked", func(t *testing.T, e *webtest.Env, p gen.Project, epic, _, _ gen.Ticket) {
			top := ticket(t, e, p, core.TicketInput{Title: "Top"})     // VAQ-4
			out := ticket(t, e, p, core.TicketInput{Title: "Outside"}) // VAQ-5
			patch(t, e, epic, core.TicketPatch{ParentID: &top.ID})
			link(t, e, out, 4)
		}, false},
		{"assigned", func(t *testing.T, e *webtest.Env, _ gen.Project, epic, _, _ gen.Ticket) {
			patch(t, e, epic, core.TicketPatch{AssigneeID: &e.Deps.Actor.ID})
		}, false},
		{"its sub-tickets done", func(t *testing.T, e *webtest.Env, _ gen.Project, _, a, b gen.Ticket) {
			done := statusID(t, e, "Done")
			patch(t, e, a, core.TicketPatch{StatusID: &done})
			patch(t, e, b, core.TicketPatch{StatusID: &done})
		}, true}, // no open sub-tickets: the board's Ready, an ordinary ticket
		{"workflow on, not approved", func(t *testing.T, e *webtest.Env, _ gen.Project, _, _, _ gen.Ticket) {
			workflowOn(t, e)
		}, false},
		{"workflow on, approved", func(t *testing.T, e *webtest.Env, _ gen.Project, epic, _, _ gen.Ticket) {
			workflowOn(t, e)
			approvePlan(t, e, epic.ID)
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, p, epic, a, b := world(t)
			c.set(t, e, p, epic, a, b)
			row := workThisPart(t, e.Client().Get("/t/VAQ-1").Body)
			if got := strings.Contains(row, line); got != c.want {
				t.Fatalf("Work it shown %v, want %v:\n%s", got, c.want, row)
			}
		})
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
	contains(t, li[1], `href="/t/VAQ-1"`, "data-work-this", ">/mcp__vaquero__work VAQ-1</code>", "data-copy",
		"hidden", "group-hover:flex", "group-focus-within:flex")
	lacks(t, li[1], "style=")
	contains(t, li[0], "group")
}

// TestTicketPageWorkThisEpicRule (VAQ-259): the epic page offers Work it
// exactly when the work prompt's step 1 would go on: every open sub-ticket
// unassigned and unclaimed, giving no readiness reason, and with no open
// blocker from outside the epic (a cancelled one blocks nothing).
func TestTicketPageWorkThisEpicRule(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket)
		work  bool
	}{
		{"cancelled outside blocker", func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket) {
			child := ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID})
			out := ticket(t, e, p, core.TicketInput{Title: "Outside"})
			if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, out.ID, "blocks", core.TicketKey{Project: "VAQ", Number: child.Number}); err != nil {
				t.Fatal(err)
			}
			cancelled := statusID(t, e, "Cancelled")
			patch(t, e, out, core.TicketPatch{StatusID: &cancelled})
		}, true},
		{"open outside blocker", func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket) {
			child := ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID})
			out := ticket(t, e, p, core.TicketInput{Title: "Outside"})
			if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, out.ID, "blocks", core.TicketKey{Project: "VAQ", Number: child.Number}); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"blocker is a sibling inside", func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket) {
			child := ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID})
			sib := ticket(t, e, p, core.TicketInput{Title: "Sibling", ParentID: epic.ID})
			if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, sib.ID, "blocks", core.TicketKey{Project: "VAQ", Number: child.Number}); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"sub-ticket assigned to the owner", func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket) {
			ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID, AssigneeID: e.Deps.Actor.ID})
		}, false},
		{"sub-ticket assigned to an agent", func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket) {
			ag, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "builder")
			if err != nil {
				t.Fatal(err)
			}
			ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID, AssigneeID: ag.ID})
		}, false},
		{"sub-ticket claimed", func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket) {
			child := ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID})
			ag, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "builder")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Deps.Core.Claim(bg, ag.ID, child.ID, 15*time.Minute); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"sub-ticket with a readiness reason", func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket) {
			child := ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID})
			// Its own plan, never approved: "Ask for plan approval."
			if _, err := e.Deps.Core.SavePlan(bg, e.Deps.Actor.ID, child.ID, "1. Do it.", 0); err != nil {
				t.Fatal(err)
			}
		}, false},
		// The control for the case above: the same child with its own plan
		// approved, so the false there comes from the child's readiness and
		// not the epic's.
		{"sub-ticket with its own plan approved", func(t *testing.T, e *webtest.Env, p gen.Project, epic gen.Ticket) {
			child := ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID})
			if _, err := e.Deps.Core.SavePlan(bg, e.Deps.Actor.ID, child.ID, "1. Do it.", 0); err != nil {
				t.Fatal(err)
			}
			approvePlan(t, e, child.ID)
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := webtest.New(t)
			p := project(t, e)
			epic := ticket(t, e, p, core.TicketInput{Title: "Epic"}) // VAQ-1
			tc.setup(t, e, p, epic)
			workflowOn(t, e)
			approvePlan(t, e, epic.ID)
			row := workThisPart(t, e.Client().Get("/t/VAQ-1").Body)
			if got := strings.Contains(row, ">/mcp__vaquero__work VAQ-1</code>"); got != tc.work {
				t.Fatalf("Work it = %v, want %v:\n%s", got, tc.work, row)
			}
		})
	}
}
