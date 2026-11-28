//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// inboxFixture is a workflow-on project with three questions and a plan
// approval waiting, oldest first, and a claim that lapsed two hours ago.
func inboxFixture(t *testing.T) (env *webtest.Env, qs []gen.Decision, approval gen.Decision) {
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
	tk := f.ticket("Build it", "")
	if _, err := c.SavePlan(ctx, owner, tk.ID, "The plan.", 0); err != nil {
		t.Fatal(err)
	}
	lapsed := f.ticket("Lapsed", "")
	at := func(ago time.Duration, fn func()) {
		c.Now = func() time.Time { return webtest.Start.Add(-ago) }
		defer func() { c.Now = func() time.Time { return webtest.Start } }()
		fn()
	}
	at(3*time.Hour, func() {
		if _, err := c.Claim(ctx, agent.ID, lapsed.ID, 0); err != nil {
			t.Fatal(err)
		}
	})
	at(2*time.Hour, func() {
		if _, err := c.ExpireClaims(ctx); err != nil {
			t.Fatal(err)
		}
	})
	for i, o := range [][2]string{{"Yes", "No"}, {"Left", "Right"}, {"Red", "Blue"}} {
		at(time.Duration(5-i)*time.Hour, func() {
			d, err := c.AskDecision(ctx, agent.ID, core.DecisionInput{ProjectID: f.project.ID, Kind: core.DecisionQuestion,
				Question: fmt.Sprintf("Question %d?", i+1), Options: []core.Option{{Label: o[0]}, {Label: o[1]}}})
			if err != nil {
				t.Fatal(err)
			}
			qs = append(qs, d)
		})
	}
	at(time.Hour, func() {
		approval, err = c.AskDecision(ctx, agent.ID, core.DecisionInput{ProjectID: f.project.ID, TicketIDs: []string{tk.ID},
			Kind: core.DecisionApproval, Subject: "plan", Question: "Approve the plan for APP-1?"})
		if err != nil {
			t.Fatal(err)
		}
	})
	return env, qs, approval
}

func decision(t *testing.T, env *webtest.Env, id string) gen.Decision {
	t.Helper()
	d, err := env.DB.RQ.GetDecision(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func cardSel(id string) string { return "#decision-" + id }

// VAQ-172: the inbox answers in place, by click and by key; keys typed in
// a note box type (Review Focus 5); a refusal shows on its card, and a
// second tab's answer is refused there (Review Focus 2); Dismiss hides a
// lapse for good in this browser. At phone, tablet and desktop widths,
// light and dark, with no sideways scroll.
func TestInbox(t *testing.T) {
	for _, w := range []int64{375, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env, qs, ap := inboxFixture(t)
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/inbox")
				p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the inbox is %d px wide at %d px", sw, w)
				}

				// By click: the card leaves and the next takes the focus.
				p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
				p.until(`!document.querySelector(` + js(cardSel(qs[0].ID)) + `)`)
				if d := decision(t, env, qs[0].ID); d.State != "answered" || d.Answer != "Yes" {
					t.Fatalf("question 1: %s %q", d.State, d.Answer)
				}
				p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)

				// By key: j to the first card, 1 for its first option.
				eval[bool](p, `(document.activeElement.blur(), true)`)
				p.key("j")
				p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)
				p.key("1")
				p.until(`!document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)
				if d := decision(t, env, qs[1].ID); d.Answer != "Left" || d.RelayedBy.Valid {
					t.Fatalf("question 2: %q", d.Answer)
				}

				// n opens the note; 1 and j typed there are text.
				p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[2].ID)) + `)`)
				p.key("n")
				note := cardSel(qs[2].ID) + ` textarea[name="note"]`
				p.until(`document.activeElement === document.querySelector(` + js(note) + `)`)
				p.key("1j")
				if v := eval[string](p, `document.querySelector(`+js(note)+`).value`); v != "1j" {
					t.Fatalf("the note reads %q", v)
				}
				if n := p.srv.requests("POST /inbox/" + qs[2].ID + "/answer"); n != 0 {
					t.Fatalf("typing in the note answered %d times", n)
				}

				// A refusal: the plan changed since it was asked.
				if _, err := env.Deps.Core.SavePlan(context.Background(), env.Deps.Actor.ID, decisionTicket(t, env, ap.ID), "A new plan.", 1); err != nil {
					t.Fatal(err)
				}
				p.click(cardSel(ap.ID) + ` button[value="Approve"]`)
				p.until(`(document.querySelector(` + js(cardSel(ap.ID)+" [data-card-error]") + `) || {}).textContent === "The plan or requirement for APP-1 changed since this was asked; ask again."`)
				if d := decision(t, env, ap.ID); d.State != "open" {
					t.Fatalf("the approval is %s", d.State)
				}

				// Two tabs: the second, holding a note, answers after the first.
				p2 := open(t, env, w, 900)
				p2.scheme(scheme)
				p2.goTo("/inbox")
				p2.openDetails(cardSel(qs[2].ID) + " details[data-note]")
				p2.typeInto(cardSel(qs[2].ID)+` textarea[name="note"]`, "x")
				p.click(cardSel(qs[2].ID) + ` button[value="Red"]`)
				p.until(`!document.querySelector(` + js(cardSel(qs[2].ID)) + `)`)
				p2.click(cardSel(qs[2].ID) + ` button[value="Blue"]`)
				p2.until(`(document.querySelector(` + js(cardSel(qs[2].ID)+" [data-card-error]") + `) || {}).textContent === "This decision is already answered."`)
				if d := decision(t, env, qs[2].ID); d.Answer != "Red" || d.AnswerNote != "1j" {
					t.Fatalf("question 3: %q %q", d.Answer, d.AnswerNote)
				}

				// Withdraw asks first, then posts with htmx: the card leaves.
				p.click(cardSel(ap.ID) + ` button[form]`)
				p.until(`document.getElementById("vq-confirm").open`)
				if n := p.srv.requests("POST /inbox/" + ap.ID + "/withdraw"); n != 0 {
					t.Fatalf("Withdraw posted %d times before the confirm", n)
				}
				p.click(`[data-confirm-ok]`)
				p.until(`!document.querySelector(` + js(cardSel(ap.ID)) + `)`)
				if d := decision(t, env, ap.ID); d.State != "withdrawn" {
					t.Fatalf("the approval is %s", d.State)
				}

				// Dismiss hides the lapse, and it stays hidden.
				p.until(`!!document.querySelector("[data-lapse] [data-dismiss]:not([hidden])")`)
				// Found and clicked in one step: the withdrawal's refreshes
				// may still replace the inbox between a query and a click.
				eval[bool](p, `(document.querySelector("[data-lapse] [data-dismiss]:not([hidden])").click(), true)`)
				p.until(`document.querySelector("[data-lapse]").hidden && document.querySelector('[data-inbox-group="check"]').hidden`)
				p.goTo("/inbox")
				p.until(`document.querySelector("[data-lapse]").hidden && document.querySelector('[data-inbox-group="check"]').hidden`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the inbox is %d px wide at %d px", sw, w)
				}
			})
		}
	}
}

// decisionTicket is the one ticket decision id names.
func decisionTicket(t *testing.T, env *webtest.Env, id string) string {
	t.Helper()
	ids, err := env.DB.RQ.ListDecisionTicketIDs(context.Background(), id)
	if err != nil || len(ids) != 1 {
		t.Fatalf("%v %v", ids, err)
	}
	return ids[0]
}

// VAQ-172: the ticket page lists the decisions naming its ticket as the
// inbox's cards and answers them in place (the workflow on; ruling W1),
// at phone, tablet and desktop widths, light and dark: the card leaves,
// focus goes to the next card, the page doesn't reload and goes no wider.
func TestTicketPageAnswersItsDecisions(t *testing.T) {
	for _, w := range []int64{375, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				ctx := context.Background()
				f := newProject(t, env, "APP")
				if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
					t.Fatal(err)
				}
				tk := f.ticket("Build it", "")
				var ids []string
				for _, q := range []string{"Which way?", "Which colour?"} {
					d, err := env.Deps.Core.AskDecision(ctx, env.Deps.Actor.ID, core.DecisionInput{ProjectID: f.project.ID, TicketIDs: []string{tk.ID},
						Kind: core.DecisionQuestion, Question: q, Options: []core.Option{{Label: "Left"}, {Label: "Right"}}})
					if err != nil {
						t.Fatal(err)
					}
					ids = append(ids, d.ID)
				}
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/t/APP-1")
				const cards = `[data-ticket-decisions] [data-decision]`
				p.until(`document.querySelectorAll("` + cards + `").length === 2`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the page is %d px wide at %d px", sw, w)
				}
				eval[bool](p, `window.vqSamePage = true`)
				first := eval[string](p, `document.querySelector("`+cards+`").id`)
				p.click(cards + ` button[value="Left"]`)
				p.until(`document.querySelectorAll("` + cards + `").length === 1`)
				if !eval[bool](p, `window.vqSamePage === true`) {
					t.Fatal("the page reloaded")
				}
				rest := ids[0]
				if first == cardSel(ids[0])[1:] {
					rest = ids[1]
				}
				p.until(`document.activeElement === document.querySelector(` + js(cardSel(rest)) + `)`)
				p.click(cards + ` button[value="Right"]`)
				p.until(`document.querySelectorAll("` + cards + `").length === 0 && !document.querySelector("[data-ticket-decisions] h2")`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the page is %d px wide at %d px", sw, w)
				}
			})
		}
	}
}

// The answer races the inbox's refresh (the review's diagnosis of the
// TestInbox flake): here the refresh lands while the answer is still on
// its way, so the answered card is replaced by a copy before its own
// answer comes back. Focus still goes to the next card once it leaves.
func TestInboxFocusSurvivesARefresh(t *testing.T) {
	env, qs, _ := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	answer := "/inbox/" + qs[0].ID + "/answer"
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "POST" && r.URL.Path == answer })
	card := js(cardSel(qs[0].ID))
	eval[bool](p, `(window.vqOld = document.querySelector(`+card+`), true)`)
	p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
	p.until(`document.querySelector(` + card + ` + " form").classList.contains("htmx-request")`)
	eval[bool](p, `(htmx.trigger(document.getElementById("inbox"), "vq:change"), true)`)
	p.until(`!!document.querySelector(` + card + `) && document.querySelector(` + card + `) !== window.vqOld`)
	release()
	p.until(`!document.querySelector(` + card + `)`)
	p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)
}

// A refresh sent while the inbox wasn't busy can come back after the
// owner has started a note (the release run's TestInbox failure: n just
// after an answer). The busy rule is asked again when the answer lands,
// so the swap waits and the note keeps its focus and text; it runs once
// the owner leaves the note empty.
func TestInboxRefreshInFlightWaitsForANote(t *testing.T) {
	env, qs, _ := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "GET" && r.URL.Path == "/inbox" })
	eval[bool](p, `(window.vqOld = document.getElementById("inbox"), htmx.trigger(window.vqOld, "vq:change"), true)`)
	p.until(`window.vqOld.classList.contains("htmx-request")`)
	note := cardSel(qs[0].ID) + ` textarea[name="note"]`
	p.openDetails(cardSel(qs[0].ID) + " details[data-note]")
	p.typeInto(note, "because")
	release()
	p.until(`!window.vqOld.classList.contains("htmx-request")`)
	p.until(`document.getElementById("inbox").hasAttribute("data-vq-deferred")`)
	if !eval[bool](p, `document.getElementById("inbox") === window.vqOld && document.activeElement === document.querySelector(`+js(note)+`) && document.activeElement.value === "because"`) {
		t.Fatal("the refresh replaced the note being typed")
	}
	eval[bool](p, `(document.activeElement.value = "", document.activeElement.blur(), true)`)
	p.until(`document.getElementById("inbox") !== window.vqOld`)
}

// An answer sent with a note refreshes the inbox once its card has gone:
// the note, unsent text while the card was there, holds nothing back, and
// Answered today shows the answer with focus on the next card. The stream
// is refused here, so the answer's own refresh is the only one.
func TestInboxAnswerWithANoteRefreshes(t *testing.T) {
	env, qs, _ := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	p.openDetails(cardSel(qs[0].ID) + " details[data-note]")
	p.typeInto(cardSel(qs[0].ID)+` textarea[name="note"]`, "because")
	p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
	p.until(`!document.querySelector(` + js(cardSel(qs[0].ID)) + `)`)
	p.until(`(function () { var g = document.querySelector('[data-inbox-group="answered"]'); return !!g && g.textContent.indexOf("Answered today (1)") >= 0 && g.textContent.indexOf("Yes") >= 0; })()`)
	p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)
	if d := decision(t, env, qs[0].ID); d.AnswerNote != "because" {
		t.Fatalf("the note reads %q", d.AnswerNote)
	}
}

// The sidebar's Inbox count follows changes: an answer drops it, a new
// question raises it, and it leaves at zero and comes back.
func TestInboxBadgeIsLive(t *testing.T) {
	env, qs, ap := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.goTo("/inbox")
	badge := `(document.querySelector("#vq-inbox-badge [data-inbox-count]") || {}).textContent`
	p.until(badge + ` === "4"`)
	p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
	p.until(badge + ` === "3"`)
	ctx := context.Background()
	if _, err := env.Deps.Core.AskDecision(ctx, env.Deps.Actor.ID, core.DecisionInput{ProjectID: ap.ProjectID, Kind: core.DecisionQuestion,
		Question: "Another?", Options: []core.Option{{Label: "Yes"}}}); err != nil {
		t.Fatal(err)
	}
	p.until(badge + ` === "4"`)
	// On another page too, and down to none.
	p.goTo("/my")
	p.until(badge + ` === "4"`)
	waiting, err := env.DB.RQ.ListInboxDecisions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range waiting {
		if err := env.Deps.Core.WithdrawDecision(ctx, env.Deps.Actor.ID, d.ID); err != nil {
			t.Fatal(err)
		}
	}
	p.until(`!!document.getElementById("vq-inbox-badge") && !document.querySelector("#vq-inbox-badge [data-inbox-count]")`)
	if _, err := env.Deps.Core.AskDecision(ctx, env.Deps.Actor.ID, core.DecisionInput{ProjectID: ap.ProjectID, Kind: core.DecisionQuestion,
		Question: "Back again?"}); err != nil {
		t.Fatal(err)
	}
	p.until(badge + ` === "1"`)
}

// VAQ-219: a refresh replaces the card while its answer is on its way,
// and core then refuses the answer (the decision was withdrawn meanwhile).
// The refusal lands on the live card, not the copy the refresh took out,
// and that card takes the focus; the next answer moves focus as usual.
// The stream is refused, so the withdrawal doesn't refresh the card away.
func TestInboxLateRefusalShows(t *testing.T) {
	env, qs, _ := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	answer := "/inbox/" + qs[0].ID + "/answer"
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "POST" && r.URL.Path == answer })
	card := js(cardSel(qs[0].ID))
	eval[bool](p, `(window.vqOld = document.querySelector(`+card+`), true)`)
	p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
	p.until(`document.querySelector(` + card + ` + " form").classList.contains("htmx-request")`)
	eval[bool](p, `(htmx.trigger(document.getElementById("inbox"), "vq:change"), true)`)
	p.until(`!!document.querySelector(` + card + `) && document.querySelector(` + card + `) !== window.vqOld`)
	if err := env.Deps.Core.WithdrawDecision(context.Background(), env.Deps.Actor.ID, qs[0].ID); err != nil {
		t.Fatal(err)
	}
	release()
	p.until(`(document.querySelector(` + js(cardSel(qs[0].ID)+" [data-card-error]") + `) || {}).textContent === "This decision was withdrawn."`)
	p.until(`document.activeElement === document.querySelector(` + card + `)`)
	p.refusalLetsGo(qs[1].ID)

	p.click(cardSel(qs[1].ID) + ` button[value="Left"]`)
	p.until(`!document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)
	p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[2].ID)) + `)`)
}

// VAQ-219: as above, but the owner moved on into another card's note
// while the answer was on its way. The late refusal still shows on the
// live card, and the focus stays in the note.
func TestInboxLateRefusalLeavesANoteElsewhere(t *testing.T) {
	env, qs, _ := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	answer := "/inbox/" + qs[0].ID + "/answer"
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "POST" && r.URL.Path == answer })
	card := js(cardSel(qs[0].ID))
	// The answer's afterRequest, where a refusal takes the focus, bubbles
	// up to the card taken out of the page: heard there, after app.js's.
	eval[bool](p, `(window.vqOld = document.querySelector(`+card+`), window.vqOld.addEventListener("htmx:afterRequest", function () { window.vqAfter = true; }), true)`)
	p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
	p.until(`document.querySelector(` + card + ` + " form").classList.contains("htmx-request")`)
	eval[bool](p, `(htmx.trigger(document.getElementById("inbox"), "vq:change"), true)`)
	p.until(`!!document.querySelector(` + card + `) && document.querySelector(` + card + `) !== window.vqOld`)
	note := cardSel(qs[1].ID) + ` textarea[name="note"]`
	p.openDetails(cardSel(qs[1].ID) + " details[data-note]")
	p.do(focus(note))
	p.until(`document.activeElement === document.querySelector(` + js(note) + `)`)
	if err := env.Deps.Core.WithdrawDecision(context.Background(), env.Deps.Actor.ID, qs[0].ID); err != nil {
		t.Fatal(err)
	}
	release()
	p.until(`window.vqAfter === true && (document.querySelector(` + js(cardSel(qs[0].ID)+" [data-card-error]") + `) || {}).textContent === "This decision was withdrawn."`)
	if !eval[bool](p, `document.activeElement === document.querySelector(`+js(note)+`)`) {
		t.Fatalf("the late refusal took the focus to %s", eval[string](p, `document.activeElement.id || document.activeElement.tagName`))
	}
}

// refusalLetsGo checks a refusal, once shown and focused, owes no more
// focus: with the owner in another card's note, another live part's swap
// (the sidebar's badge, which the stream refreshes on every change)
// leaves the focus where it is.
func (p *page) refusalLetsGo(other string) {
	p.t.Helper()
	note := cardSel(other) + ` textarea[name="note"]`
	p.openDetails(cardSel(other) + " details[data-note]")
	p.do(focus(note))
	p.until(`document.activeElement === document.querySelector(` + js(note) + `)`)
	eval[bool](p, `(window.vqBadge = document.getElementById("vq-inbox-badge"), htmx.trigger(window.vqBadge, "vq:change"), true)`)
	p.until(`!!document.getElementById("vq-inbox-badge") && document.getElementById("vq-inbox-badge") !== window.vqBadge`)
	if !eval[bool](p, `document.activeElement === document.querySelector(`+js(note)+`)`) {
		p.t.Fatalf("a later swap moved the focus to %s", eval[string](p, `document.activeElement.id || document.activeElement.tagName`))
	}
	eval[bool](p, `(document.activeElement.blur(), document.querySelector(`+js(cardSel(other)+" details[data-note]")+`).open = false, true)`)
}

// Review Focus 4 and VAQ-219: an ordinary refusal (its card never left)
// focuses the refused card once, and owes nothing after. The stream is
// refused, so the only swap after the refusal is the badge's.
func TestInboxRefusalFocusesOnce(t *testing.T) {
	env, qs, ap := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	if _, err := env.Deps.Core.SavePlan(context.Background(), env.Deps.Actor.ID, decisionTicket(t, env, ap.ID), "A new plan.", 1); err != nil {
		t.Fatal(err)
	}
	p.click(cardSel(ap.ID) + ` button[value="Approve"]`)
	p.until(`(document.querySelector(` + js(cardSel(ap.ID)+" [data-card-error]") + `) || {}).textContent === "The plan or requirement for APP-1 changed since this was asked; ask again."`)
	p.until(`document.activeElement === document.querySelector(` + js(cardSel(ap.ID)) + `)`)
	p.refusalLetsGo(qs[0].ID)
}

// VAQ-219 and the busy rule: the owner started a note in the live copy
// of the card while its old answer was on its way. The late refusal
// doesn't swap over the note: its sentence is a toast, and the text and
// focus stay.
func TestInboxLateRefusalKeepsANote(t *testing.T) {
	env, qs, _ := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	answer := "/inbox/" + qs[0].ID + "/answer"
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "POST" && r.URL.Path == answer })
	card := js(cardSel(qs[0].ID))
	eval[bool](p, `(window.vqOld = document.querySelector(`+card+`), true)`)
	p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
	p.until(`document.querySelector(` + card + ` + " form").classList.contains("htmx-request")`)
	eval[bool](p, `(htmx.trigger(document.getElementById("inbox"), "vq:change"), true)`)
	p.until(`!!document.querySelector(` + card + `) && document.querySelector(` + card + `) !== window.vqOld`)
	note := cardSel(qs[0].ID) + ` textarea[name="note"]`
	p.openDetails(cardSel(qs[0].ID) + " details[data-note]")
	p.typeInto(note, "draft")
	eval[bool](p, `(window.vqCopy = document.querySelector(`+card+`), true)`)
	if err := env.Deps.Core.WithdrawDecision(context.Background(), env.Deps.Actor.ID, qs[0].ID); err != nil {
		t.Fatal(err)
	}
	release()
	p.until(`!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf("This decision was withdrawn.") >= 0`)
	if !eval[bool](p, `document.querySelector(`+card+`) === window.vqCopy && document.activeElement === document.querySelector(`+js(note)+`) && document.activeElement.value === "draft"`) {
		t.Fatal("the late refusal swapped over the note being typed")
	}
}

// VAQ-219: as above, but the refresh came after the withdrawal, so no
// copy of the card is left: the refusal's sentence is a toast, and the
// next answer moves focus as usual.
func TestInboxLateRefusalWithoutItsCard(t *testing.T) {
	env, qs, _ := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	answer := "/inbox/" + qs[0].ID + "/answer"
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.Method == "POST" && r.URL.Path == answer })
	card := js(cardSel(qs[0].ID))
	p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
	p.until(`document.querySelector(` + card + ` + " form").classList.contains("htmx-request")`)
	if err := env.Deps.Core.WithdrawDecision(context.Background(), env.Deps.Actor.ID, qs[0].ID); err != nil {
		t.Fatal(err)
	}
	eval[bool](p, `(htmx.trigger(document.getElementById("inbox"), "vq:change"), true)`)
	p.until(`!document.querySelector(` + card + `)`)
	release()
	p.until(`!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf("This decision was withdrawn.") >= 0`)
	if eval[bool](p, `!!document.querySelector(`+card+`)`) {
		t.Fatal("the refused card came back")
	}

	p.click(cardSel(qs[1].ID) + ` button[value="Left"]`)
	p.until(`!document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)
	p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[2].ID)) + `)`)
}

// VAQ-219: an answer whose request fails outright leaves its card, says
// so in a toast, and forgets the focus it would have moved: the next
// answer moves focus as usual.
func TestInboxFailedAnswerClearsPending(t *testing.T) {
	env, qs, _ := inboxFixture(t)
	p := open(t, env, 1280, 900)
	p.goTo("/inbox")
	p.until(`document.querySelectorAll("[data-inbox] [data-decision]").length === 4`)
	answer := "/inbox/" + qs[0].ID + "/answer"
	p.srv.failWhen(func(r *http.Request) bool { return r.Method == "POST" && r.URL.Path == answer })
	p.click(cardSel(qs[0].ID) + ` button[value="Yes"]`)
	p.until(`!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf("The answer couldn't be sent. Try again.") >= 0`)
	if !eval[bool](p, `!!document.querySelector(`+js(cardSel(qs[0].ID))+`)`) {
		t.Fatal("the card left after a failed answer")
	}
	if d := decision(t, env, qs[0].ID); d.State != "open" {
		t.Fatalf("question 1 is %s", d.State)
	}
	p.srv.failWhen(nil)
	p.click(cardSel(qs[1].ID) + ` button[value="Left"]`)
	p.until(`!document.querySelector(` + js(cardSel(qs[1].ID)) + `)`)
	p.until(`document.activeElement === document.querySelector(` + js(cardSel(qs[2].ID)) + `)`)
}
