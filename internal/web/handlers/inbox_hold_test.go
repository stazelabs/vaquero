package handlers_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// button is the <button …> tag in card whose attributes hold attr ("" when
// none).
func button(card, attr string) string {
	for _, m := range regexp.MustCompile(`<button[^>]*>`).FindAllString(card, -1) {
		if strings.Contains(m, attr) {
			return m
		}
	}
	return ""
}

// lastQuestion is an open question on a backlog ticket in a workflow-on
// project, the only one naming it, so its card offers the pair.
func lastQuestion(t *testing.T, e *webtest.Env, p gen.Project, title string, rec string) (gen.Ticket, gen.Decision) {
	t.Helper()
	tk := ticket(t, e, p, core.TicketInput{Title: title, StatusID: statusIn(t, e, p, "Backlog")})
	q := ask(t, e, agent(t, e).ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionQuestion,
		Question: "Which colour?", Options: []core.Option{{Label: "Red"}, {Label: "Blue"}}, Recommended: rec})
	return tk, q
}

func statusOf(t *testing.T, e *webtest.Env, id string) string {
	t.Helper()
	tk, err := e.Deps.R.GetTicket(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.Deps.R.GetStatus(bg, tk.StatusID)
	if err != nil {
		t.Fatal(err)
	}
	return s.Name
}

// VAQ-222: the last question on a backlog ticket offers each option twice,
// moving on and holding; the recommended option's move-on is the filled
// button. A question another open question shares, and any card in a
// workflow-off project, offer one button per option.
func TestInboxCardPair(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	_, last := lastQuestion(t, e, p, "Paint it", "Blue")
	shared := ticket(t, e, p, core.TicketInput{Title: "Shared", StatusID: statusIn(t, e, p, "Backlog")})
	var two []gen.Decision
	for range 2 {
		two = append(two, ask(t, e, agent(t, e).ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{shared.ID}, Kind: core.DecisionQuestion,
			Question: "Which way?", Options: []core.Option{{Label: "Left"}, {Label: "Right"}}}))
	}
	page := e.Client().Get("/inbox").Body
	c := inboxCard(t, page, last.ID)
	contains(t, c, "Blue, move to Todo", "Blue, hold", "Red, move to Todo", "Red, hold", `name="pair" value="1"`,
		`name="hold" value="Red"`, `data-option-hold="1"`, `data-option-hold="2"`)
	if b := button(c, `data-option="1"`); !strings.Contains(b, `value="Blue"`) || !strings.Contains(b, "bg-accent") {
		t.Fatalf("the recommended move-on isn't first and filled: %s", b)
	}
	if b := button(c, `data-option-hold="1"`); strings.Contains(b, "bg-accent") {
		t.Fatalf("the hold button is filled: %s", b)
	}
	if b := button(c, `data-option="2"`); strings.Contains(b, "bg-accent") {
		t.Fatalf("an option not recommended is filled: %s", b)
	}
	for _, d := range two {
		c := inboxCard(t, page, d.ID)
		lacks(t, c, ", hold", "move to Todo", "data-option-hold", `name="pair"`)
		if strings.Count(c, `name="option"`) != 2 {
			t.Fatalf("not one button per option: %s", c)
		}
	}

	// Workflow off: as before.
	off := newProjectKey(t, e, "OFF", "Off")
	_, q := lastQuestion(t, e, off, "Off ticket", "")
	c = inboxCard(t, e.Client().Get("/inbox").Body, q.ID)
	lacks(t, c, ", hold", "move to Todo", "data-option-hold", `name="pair"`)

	// A plan approval: Approve is paired ("build it"), Request changes isn't.
	tk := ticket(t, e, p, core.TicketInput{Title: "Build it"})
	savePlan(t, e, tk.ID, "The plan.", 0)
	ap := planApproval(t, e, agent(t, e).ID, p, tk.ID)
	c = inboxCard(t, e.Client().Get("/inbox").Body, ap.ID)
	contains(t, c, "Approve, build it", "Approve, hold", "Request changes")
	lacks(t, c, "Request changes, hold", `value="Request changes" data-option-hold`)
}

// The form says which: option with pair moves on, hold holds (a toast
// without htmx says how to go ahead), option without pair where the pair
// applies holds (a card drawn before the upgrade, ruling 1).
func TestInboxAnswerPair(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	c := e.Client()

	tk, q := lastQuestion(t, e, p, "Move on", "")
	r := c.PostHX("/inbox/"+q.ID+"/answer", url.Values{"option": {"Red"}, "pair": {"1"}})
	if r.Status != http.StatusOK || strings.TrimSpace(r.Body) != "" {
		t.Fatalf("%d %q", r.Status, r.Body)
	}
	if s := statusOf(t, e, tk.ID); s != "Todo" {
		t.Fatalf("moved on to %s", s)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM decisions WHERE id = ? AND answer = 'Red' AND held = 0`, q.ID); n != 1 {
		t.Fatal("not answered and moved on")
	}

	// An htmx hold, and the ruling-1 fallback, say so with a toast.
	for _, form := range []url.Values{{"hold": {"Blue"}, "pair": {"1"}}, {"option": {"Blue"}}} {
		_, hq := lastQuestion(t, e, p, "Hold by htmx", "")
		r = c.PostHX("/inbox/"+hq.ID+"/answer", form)
		got := r.Header.Get("HX-Trigger-After-Settle")
		if r.Status != http.StatusOK || !strings.Contains(got, `"vq:refresh"`) || !strings.Contains(got, `"message":"Answered and held. Press Go when it should go ahead."`) {
			t.Fatalf("%d %q", r.Status, got)
		}
	}

	tk, q = lastQuestion(t, e, p, "Hold it", "")
	r = c.Post("/inbox/"+q.ID+"/answer", url.Values{"hold": {"Blue"}, "pair": {"1"}})
	if r.Status != http.StatusSeeOther || r.Location != "/inbox" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Answered and held. Press Go when it should go ahead.")
	if n := dbCount(t, e, `SELECT count(*) FROM decisions WHERE id = ? AND answer = 'Blue' AND held = 1`, q.ID); n != 1 {
		t.Fatal("not held")
	}
	if s := statusOf(t, e, tk.ID); s != "Backlog" {
		t.Fatalf("a hold moved it to %s", s)
	}

	tk, q = lastQuestion(t, e, p, "Old card", "")
	r = c.Post("/inbox/"+q.ID+"/answer", url.Values{"option": {"Red"}})
	contains(t, c.Follow(r).Body, "Answered and held. Press Go when it should go ahead.")
	if n := dbCount(t, e, `SELECT count(*) FROM decisions WHERE id = ? AND held = 1`, q.ID); n != 1 {
		t.Fatal("an option without pair didn't hold")
	}
	if s := statusOf(t, e, tk.ID); s != "Backlog" {
		t.Fatalf("moved to %s", s)
	}

	// Where no pair applies, option alone is a plain answer, and a hold
	// is refused with core's sentence.
	plain := ask(t, e, agent(t, e).ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "No ticket?", Options: []core.Option{{Label: "Yes"}}})
	r = c.PostHX("/inbox/"+plain.ID+"/answer", url.Values{"hold": {"Yes"}})
	contains(t, r.Body, "Only an answer that moves something on can be held.")
	r = c.Post("/inbox/"+plain.ID+"/answer", url.Values{"option": {"Yes"}})
	contains(t, c.Follow(r).Body, "Answered.")
	if n := dbCount(t, e, `SELECT count(*) FROM decisions WHERE id = ? AND state = 'answered' AND held = 0`, plain.ID); n != 1 {
		t.Fatal("not a plain answer")
	}
}

// On hold lists the held decisions (Answered today doesn't); Go takes the
// step and the card leaves; /decisions/{id} opens the inbox at its card.
func TestInboxOnHold(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	c := e.Client()
	tk, q := lastQuestion(t, e, p, "Hold it", "")
	if r := c.PostHX("/inbox/"+q.ID+"/answer", url.Values{"hold": {"Blue"}, "pair": {"1"}}); strings.TrimSpace(r.Body) != "" {
		t.Fatalf("%q", r.Body)
	}
	page := c.Get("/inbox").Body
	held := inboxGroup(page, "held")
	if groupCount(t, held) != "1" {
		t.Fatalf("on hold: %s", held)
	}
	card := inboxCard(t, held, q.ID)
	contains(t, card, "Which colour?", "Blue", "held", "Go: move to Todo", `action="/inbox/`+q.ID+`/go"`, `data-decision="`+q.ID+`"`)
	lacks(t, card, `name="option"`, `name="hold"`)
	lacks(t, page, "Answered today", "Nothing needs you.")
	if !strings.Contains(page, "On hold") {
		t.Fatal("no On hold heading")
	}

	// Holds don't count in the sidebar (ruling 3).
	lacks(t, sidebar(t, page), "data-inbox-count")

	if r := c.Get("/decisions/" + q.ID); r.Status != http.StatusFound || r.Location != "/inbox#decision-"+q.ID {
		t.Fatalf("%d %q", r.Status, r.Location)
	}

	r := c.PostHX("/inbox/"+q.ID+"/go", url.Values{"back": {"/inbox"}})
	if r.Status != http.StatusOK || strings.TrimSpace(r.Body) != "" || !refreshesAfterSettle(r) {
		t.Fatalf("%d %q", r.Status, r.Body)
	}
	if s := statusOf(t, e, tk.ID); s != "Todo" {
		t.Fatalf("Go moved it to %s", s)
	}
	page = c.Get("/inbox").Body
	if inboxGroup(page, "held") != "" {
		t.Fatal("still on hold")
	}
	contains(t, inboxGroup(page, "answered"), "Which colour?")

	// A second Go is refused on the card; without htmx, as a toast.
	r = c.PostHX("/inbox/"+q.ID+"/go", nil)
	contains(t, r.Body, `id="decision-`+q.ID+`"`, "That isn&#39;t on hold.")
	r = c.Post("/inbox/"+q.ID+"/go", nil)
	if r.Status != http.StatusSeeOther {
		t.Fatalf("%d", r.Status)
	}
	contains(t, c.Follow(r).Body, "That isn&#39;t on hold.")

	// The filters narrow On hold too.
	_, q2 := lastQuestion(t, e, p, "Hold another", "")
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, q2.ID, core.Answer{Option: "Red", Hold: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(inboxGroup(c.Get("/inbox?kind=question").Body, "held"), q2.ID) {
		t.Fatal("kind=question drops On hold")
	}
	if inboxGroup(c.Get("/inbox?kind=approval").Body, "held") != "" || inboxGroup(c.Get("/inbox?project=NOPE").Body, "held") != "" {
		t.Fatal("a filter keeps On hold")
	}
}

// The ticket page shows a held decision naming the ticket with its Go,
// the workflow on; Go there returns to the ticket.
func TestTicketPageHeldDecision(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Build it"})
	savePlan(t, e, tk.ID, "The plan.", 0)
	ap := planApproval(t, e, agent(t, e).ID, p, tk.ID)
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, ap.ID, core.Answer{Option: "Approve", Hold: true}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	page := c.Get("/t/VAQ-1").Body
	contains(t, page, "Approved, on hold. Press Go.")
	card := inboxCard(t, page, ap.ID)
	contains(t, card, "Go: build it", `action="/inbox/`+ap.ID+`/go"`, `name="back" value="/t/VAQ-1"`)
	r := c.Post("/inbox/"+ap.ID+"/go", url.Values{"back": {"/t/VAQ-1"}})
	if r.Status != http.StatusSeeOther || r.Location != "/t/VAQ-1" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	page = c.Follow(r).Body
	lacks(t, page, `id="decision-`+ap.ID+`"`, "on hold")
}

// VAQ-243: a hold made before the workflow was switched off stays in On
// hold with a plain Go (no step named); Go clears it and moves nothing.
func TestInboxHeldAfterWorkflowOff(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	c := e.Client()
	tk, q := lastQuestion(t, e, p, "Hold it", "")
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, q.ID, core.Answer{Option: "Blue", Hold: true}); err != nil {
		t.Fatal(err)
	}
	off := false
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{Workflow: &off}); err != nil {
		t.Fatal(err)
	}
	card := inboxCard(t, inboxGroup(c.Get("/inbox").Body, "held"), q.ID)
	contains(t, card, "Which colour?", `action="/inbox/`+q.ID+`/go"`)
	lacks(t, card, "Go: move to Todo")
	if r := c.PostHX("/inbox/"+q.ID+"/go", url.Values{"back": {"/inbox"}}); r.Status != http.StatusOK || strings.TrimSpace(r.Body) != "" {
		t.Fatalf("%d %q", r.Status, r.Body)
	}
	if inboxGroup(c.Get("/inbox").Body, "held") != "" {
		t.Fatal("still on hold")
	}
	if s := statusOf(t, e, tk.ID); s != "Backlog" {
		t.Fatalf("Go moved it to %s with the workflow off", s)
	}
}

// VAQ-244: a child's page shows its epic's held plan approval with Go,
// found through readiness's DecisionID; Go there returns to the child.
func TestTicketPageEpicHeldCard(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	epic := ticket(t, e, p, core.TicketInput{Title: "Epic"})             // VAQ-1
	ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: epic.ID}) // VAQ-2
	savePlan(t, e, epic.ID, "1. Child.", 0)
	ap := planApproval(t, e, agent(t, e).ID, p, epic.ID)
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, ap.ID, core.Answer{Option: "Approve", Hold: true}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	page := c.Get("/t/VAQ-2").Body
	contains(t, page, "Approved, on hold. Press Go.")
	card := inboxCard(t, page, ap.ID)
	contains(t, card, "Go: build it", `action="/inbox/`+ap.ID+`/go"`, `name="back" value="/t/VAQ-2"`)
	r := c.Post("/inbox/"+ap.ID+"/go", url.Values{"back": {"/t/VAQ-2"}})
	if r.Status != http.StatusSeeOther || r.Location != "/t/VAQ-2" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	lacks(t, c.Follow(r).Body, `id="decision-`+ap.ID+`"`, "on hold")
}

// VAQ-244: hold with an empty value holds a written answer: the text is
// the answer and the step waits for Go.
func TestFreeTextAnswerHeld(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Ask it", StatusID: statusIn(t, e, p, "Backlog")})
	q := ask(t, e, agent(t, e).ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionQuestion,
		Question: "What name?"})
	c := e.Client()
	if r := c.PostHX("/inbox/"+q.ID+"/answer", url.Values{"hold": {""}, "text": {"Call it Rio"}}); strings.TrimSpace(r.Body) != "" {
		t.Fatalf("%d %q", r.Status, r.Body)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM decisions WHERE id = ? AND state = 'answered' AND held = 1 AND answer = 'Call it Rio'`, q.ID); n != 1 {
		t.Fatal("the written answer wasn't held")
	}
	if s := statusOf(t, e, tk.ID); s != "Backlog" {
		t.Fatalf("a held answer moved it to %s", s)
	}
	contains(t, inboxCard(t, inboxGroup(c.Get("/inbox").Body, "held"), q.ID), "Call it Rio", "Go: move to Todo")
}
