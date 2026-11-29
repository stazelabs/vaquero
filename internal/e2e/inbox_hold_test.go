//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// holdFixture is a workflow-on project with three backlog tickets, each
// named by one open question (so each card offers the pair), oldest
// first, and a fourth whose question was answered and held an hour ago.
func holdFixture(t *testing.T) (env *webtest.Env, tickets []gen.Ticket, qs []gen.Decision, held gen.Decision, heldTicket gen.Ticket) {
	t.Helper()
	env = webtest.New(t)
	ctx := context.Background()
	c := env.Deps.Core
	owner := env.Deps.Actor.ID
	f := newProject(t, env, "APP")
	if _, err := c.UpdateProject(ctx, owner, f.project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	agent, err := c.EnsureAgent(ctx, owner, "claude")
	if err != nil {
		t.Fatal(err)
	}
	at := func(ago time.Duration, fn func()) {
		c.Now = func() time.Time { return webtest.Start.Add(-ago) }
		defer func() { c.Now = func() time.Time { return webtest.Start } }()
		fn()
	}
	askOn := func(tk gen.Ticket, q string) gen.Decision {
		d, err := c.AskDecision(ctx, agent.ID, core.DecisionInput{ProjectID: f.project.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionQuestion,
			Question: q, Options: []core.Option{{Label: "Red"}, {Label: "Blue"}}})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	heldTicket = f.ticket("Held one", "Backlog")
	at(3*time.Hour, func() { held = askOn(heldTicket, "Held question?") })
	at(time.Hour, func() {
		if _, err := c.AnswerDecision(ctx, owner, held.ID, core.Answer{Option: "Blue", Hold: true}); err != nil {
			t.Fatal(err)
		}
	})
	for i := range 3 {
		tk := f.ticket(fmt.Sprintf("Ticket %d", i+1), "Backlog")
		at(time.Duration(30-i)*time.Minute, func() { qs = append(qs, askOn(tk, fmt.Sprintf("Question %d?", i+1))) })
		tickets = append(tickets, tk)
	}
	return env, tickets, qs, held, heldTicket
}

// statusName is ticket id's status now.
func statusName(t *testing.T, env *webtest.Env, id string) string {
	t.Helper()
	ctx := context.Background()
	tk, err := env.DB.RQ.GetTicket(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s, err := env.DB.RQ.GetStatus(ctx, tk.StatusID)
	if err != nil {
		t.Fatal(err)
	}
	return s.Name
}

// VAQ-222: clicking "…, move to Todo" moves the ticket on; 1 moves on and
// Shift+1 holds; Go on an On hold card resumes it and the next card takes
// the focus. At phone, tablet and desktop widths, light and dark, with no
// sideways scroll.
func TestInboxMoveOnAndHold(t *testing.T) {
	for _, w := range []int64{375, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env, tks, qs, held, heldTk := holdFixture(t)
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/inbox")
				p.until(`document.querySelectorAll('[data-inbox-group="decide"] [data-decision]').length === 3 && document.querySelectorAll('[data-inbox-group="held"] [data-decision]').length === 1`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the inbox is %d px wide at %d px", sw, w)
				}

				// By click: Red, move to Todo.
				p.click(cardSel(qs[0].ID) + ` button[name="option"][value="Red"]`)
				p.until(`!document.querySelector('[data-inbox-group="decide"] ` + cardSel(qs[0].ID) + `')`)
				if s := statusName(t, env, tks[0].ID); s != "Todo" {
					t.Fatalf("ticket 1 is in %s", s)
				}
				p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)

				// 1 moves on.
				p.key("1")
				p.until(`!document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)
				if d := decision(t, env, qs[1].ID); d.Answer != "Red" || d.Held != 0 {
					t.Fatalf("question 2: %q held %d", d.Answer, d.Held)
				}
				if s := statusName(t, env, tks[1].ID); s != "Todo" {
					t.Fatalf("ticket 2 is in %s", s)
				}

				// Shift+1 holds: the card goes to On hold, the ticket stays.
				p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[2].ID)) + `)`)
				p.key("!")
				p.until(`!!document.querySelector('[data-inbox-group="held"] ` + cardSel(qs[2].ID) + `')`)
				p.until(`!!document.querySelector('#vq-toast') && document.querySelector('#vq-toast').textContent.includes('Answered and held. Press Go when it should go ahead.')`)
				if d := decision(t, env, qs[2].ID); d.Answer != "Red" || d.Held != 1 {
					t.Fatalf("question 3: %q held %d", d.Answer, d.Held)
				}
				if s := statusName(t, env, tks[2].ID); s != "Backlog" {
					t.Fatalf("a hold moved ticket 3 to %s", s)
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the inbox is %d px wide at %d px", sw, w)
				}

				// Go on the older held card: it resumes, its ticket moves
				// on, and the next card (question 3's, held) takes the focus.
				p.until(`document.querySelectorAll('[data-inbox-group="held"] [data-decision]').length === 2`)
				eval[bool](p, `(document.activeElement.blur(), true)`)
				p.click(cardSel(held.ID) + ` button[data-go]`)
				p.until(`!document.querySelector(` + js(cardSel(held.ID)) + `)`)
				if d := decision(t, env, held.ID); d.Held != 0 {
					t.Fatal("still held")
				}
				if s := statusName(t, env, heldTk.ID); s != "Todo" {
					t.Fatalf("Go moved the held ticket to %s", s)
				}
				p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[2].ID)) + `)`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the inbox is %d px wide at %d px", sw, w)
				}
			})
		}
	}
}

// VAQ-244: Go on the ticket page's held card resumes the approval, and the
// card leaves without a reload.
func TestE2ETicketPageGo(t *testing.T) {
	env := webtest.New(t)
	ctx := context.Background()
	c := env.Deps.Core
	owner := env.Deps.Actor.ID
	f := newProject(t, env, "APP")
	if _, err := c.UpdateProject(ctx, owner, f.project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Build it", "")
	if _, err := c.SavePlan(ctx, owner, tk.ID, "The plan.", 0); err != nil {
		t.Fatal(err)
	}
	ap, err := c.AskDecision(ctx, owner, core.DecisionInput{ProjectID: f.project.ID, TicketIDs: []string{tk.ID},
		Kind: core.DecisionApproval, Subject: "plan", Question: "Approve the plan?"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerDecision(ctx, owner, ap.ID, core.Answer{Option: core.ApproveLabel, Hold: true}); err != nil {
		t.Fatal(err)
	}
	p := open(t, env, 1280, 900)
	p.goTo("/t/APP-1")
	card := `[data-ticket-decisions] ` + cardSel(ap.ID)
	p.until(`!!document.querySelector(` + js(card) + `)`)
	eval[bool](p, `window.vqSamePage = true`)
	p.click(card + ` form[action="/inbox/` + ap.ID + `/go"] button`)
	p.until(`!document.querySelector(` + js(card) + `)`)
	if !eval[bool](p, `window.vqSamePage === true`) {
		t.Fatal("the page reloaded")
	}
	if d := decision(t, env, ap.ID); d.Held != 0 || d.State != "answered" {
		t.Fatalf("after Go: held %d state %s", d.Held, d.State)
	}
	p.until(`!document.body.textContent.includes("Approved, on hold. Press Go.")`)
}
