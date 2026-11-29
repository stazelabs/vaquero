package handlers_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// keysWorld is VAQ with VAQ-1 (the page), VAQ-2, and VAQ-3 moved to OTH
// (now OTH-1, so "VAQ-3" is an old key); the workflow on.
func keysWorld(t *testing.T) (*webtest.Env, gen.Project, gen.Ticket) {
	t.Helper()
	e := webtest.New(t)
	p := project(t, e)
	workflowOn(t, e)
	one := ticket(t, e, p, core.TicketInput{Title: "Page"})
	ticket(t, e, p, core.TicketInput{Title: "Second"})
	moved := ticket(t, e, p, core.TicketInput{Title: "Moved away"})
	oth, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.MoveTicketToProject(bg, e.Deps.Actor.ID, moved.ID, oth.ID, 0); err != nil {
		t.Fatal(err)
	}
	return e, p, one
}

// VAQ-226: a ticket's text names tickets, projects and decisions; each
// that resolves is a link, an old key leads to the key now, and a miss or
// a code span stays plain. The API keeps the raw text.
func TestTicketPageLinksKeys(t *testing.T) {
	e, p, one := keysWorld(t)
	tok := e.Token(t)
	other := ask(t, e, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Other?"})
	text := "See VAQ-2, VAQ-3 and OTH; decision " + other.ID + "; VAQ-99999 and `VAQ-2` as code."
	if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, one.ID, core.TicketPatch{Body: &text}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, one.ID, text); err != nil {
		t.Fatal(err)
	}
	savePlan(t, e, one.ID, text, 0)
	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddWorkLog(bg, agent.ID, one.ID, text); err != nil {
		t.Fatal(err)
	}
	ask(t, e, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{one.ID}, Kind: core.DecisionQuestion, Question: text})

	page := e.Client().Get("/t/VAQ-1").Body
	// Five texts: the description, a comment, the plan, a work log entry
	// and a decision card's question.
	if n := strings.Count(page, `<a href="/t/VAQ-2" title="VAQ-2 · Second" rel="nofollow">VAQ-2</a>`); n != 5 {
		t.Errorf("VAQ-2 linked %d times, want 5", n)
	}
	if n := strings.Count(page, `<a href="/t/OTH-1" title="OTH-1 · Moved away" rel="nofollow">VAQ-3</a>`); n != 5 {
		t.Errorf("the old key VAQ-3 linked %d times to OTH-1, want 5", n)
	}
	if n := strings.Count(page, `<a href="/p/OTH" title="OTH · Other" rel="nofollow">OTH</a>`); n != 5 {
		t.Errorf("OTH linked %d times, want 5", n)
	}
	if n := strings.Count(page, `<a href="/decisions/`+other.ID+`"`); n != 5 {
		t.Errorf("the decision id linked %d times, want 5", n)
	}
	if n := strings.Count(page, "<code>VAQ-2</code>"); n != 5 {
		t.Errorf("%d plain code spans, want 5", n)
	}
	lacks(t, page, `/t/VAQ-99999`, `<a href="/t/VAQ-2" title="VAQ-2 · Second"><code>`)

	raw := e.Client().API("GET", "/api/v1/tickets/VAQ-1", tok, nil).Body
	contains(t, raw, "See VAQ-2, VAQ-3 and OTH")
	lacks(t, raw, `<a href`)
}

// VAQ-226: a page names its tickets and decisions in one read each,
// however many, and none when it names none.
func TestPageLinksOneQuery(t *testing.T) {
	e, p, one := keysWorld(t)
	var keys []string
	for i := range 50 {
		tk := ticket(t, e, p, core.TicketInput{Title: fmt.Sprintf("T%d", i)})
		keys = append(keys, core.TicketKey{Project: "VAQ", Number: tk.Number}.String())
	}
	body := func(from, to int) string { return strings.Join(keys[from:to], " ") }
	if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, one.ID, core.TicketPatch{Body: new(body(0, 20))}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, one.ID, body(20, 35)); err != nil {
		t.Fatal(err)
	}
	savePlan(t, e, one.ID, body(35, 45), 0)
	ask(t, e, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{one.ID}, Kind: core.DecisionQuestion, Question: body(45, 50)})

	tickets := &navCountingDB{DBTX: e.DB.R, name: "ListTicketsByKeys"}
	decisions := &navCountingDB{DBTX: tickets, name: "ListDecisionIDs"}
	e.Deps.R = gen.New(decisions)
	e.Rebuild()
	page := e.Client().Get("/t/VAQ-1").Body
	for _, k := range keys {
		contains(t, page, `<a href="/t/`+k+`"`)
	}
	if tickets.count() != 1 || decisions.count() != 0 {
		t.Errorf("%d ListTicketsByKeys and %d ListDecisionIDs reads, want 1 and 0", tickets.count(), decisions.count())
	}
}

// A page naming nothing asks nothing.
func TestPageNamingNothingReadsNoKeys(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ask(t, e, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Which one?"})
	tickets := &navCountingDB{DBTX: e.DB.R, name: "ListTicketsByKeys"}
	decisions := &navCountingDB{DBTX: tickets, name: "ListDecisionIDs"}
	e.Deps.R = gen.New(decisions)
	e.Rebuild()
	contains(t, e.Client().Get("/inbox").Body, "Which one?")
	if tickets.count() != 0 || decisions.count() != 0 {
		t.Errorf("a page naming nothing read keys (%d) or decisions (%d)", tickets.count(), decisions.count())
	}
}

// VAQ-226, AA-R7: a history line's actor links Activity filtered by who,
// and the keys in a sentence link.
func TestHistoryLinks(t *testing.T) {
	e, _, one := keysWorld(t)
	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddComment(bg, agent.ID, one.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, one.ID, core.TicketPatch{Title: new("Renamed")}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, one.ID, "blocks", core.TicketKey{Project: "VAQ", Number: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, one.ID, core.RefInput{Kind: "other", Target: "https://example.com/x"}); err != nil {
		t.Fatal(err)
	}
	page := e.Client().Get("/t/VAQ-1").Body
	contains(t, page, `href="/p/VAQ/activity?who=agent%3Aclaude"`, `href="/p/VAQ/activity?who=owner"`, `<a href="/t/VAQ-2"`)
	// The key of the ticket whose page it is isn't a link to itself.
	lacks(t, page, `<a href="/t/VAQ-1" title`)
}

// VAQ-226: a moved ticket's own page names its old key in the move line as
// text; it isn't a link to the page itself.
func TestOldKeyOnOwnPageIsText(t *testing.T) {
	e, _, _ := keysWorld(t)
	page := e.Client().Get("/t/OTH-1").Body
	contains(t, page, "VAQ-3")
	lacks(t, page, `<a href="/t/OTH-1" title`)
}

// VAQ-226, AA-R6: a decision id leads where its answer is.
func TestDecisionLinkTargets(t *testing.T) {
	e, p, one := keysWorld(t)
	c := e.Client()
	where := func(id string) string {
		r := c.Get("/decisions/" + id)
		if r.Status != http.StatusFound {
			t.Fatalf("%s: %d", id, r.Status)
		}
		return r.Location
	}
	mk := func(tickets ...string) gen.Decision {
		return ask(t, e, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: tickets, Kind: core.DecisionQuestion, Question: "Which?", Options: []core.Option{{Label: "A"}, {Label: "B"}}})
	}
	answer := func(d gen.Decision) {
		if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, d.ID, core.Answer{Option: "A"}); err != nil {
			t.Fatal(err)
		}
	}
	open := mk(one.ID)
	if got := where(open.ID); got != "/inbox#decision-"+open.ID {
		t.Errorf("open: %q", got)
	}
	named := mk(one.ID)
	answer(named)
	if got := where(named.ID); got != "/p/VAQ/activity?ticket=VAQ-1&kind=decisions" {
		t.Errorf("answered with a ticket: %q", got)
	}
	none := mk()
	answer(none)
	if got := where(none.ID); got != "/p/VAQ/activity?kind=decisions" {
		t.Errorf("answered with none: %q", got)
	}
	gone := mk()
	if err := e.Deps.Core.WithdrawDecision(bg, e.Deps.Actor.ID, gone.ID); err != nil {
		t.Fatal(err)
	}
	if got := where(gone.ID); got != "/p/VAQ/activity?kind=decisions" {
		t.Errorf("withdrawn: %q", got)
	}
	if got := where("01M8M15FGWAPEK2BFHCXAGPHSB"); got != "/inbox" {
		t.Errorf("unknown: %q", got)
	}
	if got := where("not-an-id"); got != "/inbox" {
		t.Errorf("invalid: %q", got)
	}
}

// VAQ-226: the inbox's cards link the keys in their question, and the
// page reads its keys once.
func TestInboxCardsLinkKeys(t *testing.T) {
	e, p, _ := keysWorld(t)
	for range 3 {
		ask(t, e, e.Deps.Actor.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Should VAQ-2 go before VAQ-3?"})
	}
	cdb := &navCountingDB{DBTX: e.DB.R, name: "ListTicketsByKeys"}
	e.Deps.R = gen.New(cdb)
	e.Rebuild()
	page := e.Client().Get("/inbox").Body
	contains(t, page, `<a href="/t/VAQ-2"`, `<a href="/t/OTH-1"`)
	if cdb.count() != 1 {
		t.Errorf("%d key reads for the inbox, want 1", cdb.count())
	}
}

// VAQ-226, AA-R5: every Markdown text in a handler goes through the
// linker, so none calls markdown.Render by itself.
func TestMarkdownGoesThroughTheLinker(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "markdown.Render(") {
			t.Errorf("%s calls markdown.Render; use the page's linker (linkSet)", f)
		}
	}
}
