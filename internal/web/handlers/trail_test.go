package handlers_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-345: an assumption is asked over the API with basis and source, a
// found ruling with its source, and both come back on the decision;
// refusals name their field.
func TestAPIDecisionBasis(t *testing.T) {
	_, c, tok := apiWorld(t)
	c.Agent = "claude"
	r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "question",
		"question": "Assumed: one SQLite file.", "basis": "assumed", "source": "brief rev 1"})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var d api.Decision
	decode(t, r.Body, &d)
	if d.Basis != "assumed" || d.Source != "brief rev 1" || len(d.Options) != 1 || d.Options[0].Label != "Confirm" || d.Step != nil {
		t.Fatalf("%+v", d)
	}
	r = c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "ruling", "question": "Licence?",
		"basis": "found", "source": "LICENSE", "answer": map[string]any{"text": "Apache 2.0"}})
	decode(t, r.Body, &d)
	if r.Status != 201 || d.Basis != "found" || d.Source != "LICENSE" || d.State != "answered" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// A plain decision carries neither.
	r = c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "question", "question": "Plain?"})
	if r.Status != 201 || strings.Contains(r.Body, `"basis"`) || strings.Contains(r.Body, `"source"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	for _, tc := range []struct {
		body        map[string]any
		field, want string
	}{
		{map[string]any{"project": "VAQ", "kind": "question", "question": "Q?", "basis": "found", "source": "x"}, "basis", "Only a ruling is recorded as found."},
		{map[string]any{"project": "VAQ", "kind": "ruling", "question": "Q?", "basis": "found", "answer": map[string]any{"text": "A"}}, "source", "Say where it was found: a document, a ticket or a commit."},
		{map[string]any{"project": "VAQ", "kind": "question", "question": "Q?", "source": "x"}, "source", "Only an assumption or a found ruling has a source."},
	} {
		r := c.API("POST", "/api/v1/decisions", tok, tc.body)
		var e apiErrBody
		decode(t, r.Body, &e)
		if r.Status != 422 || e.Error.Fields[tc.field] != tc.want {
			t.Errorf("%v: %d %s", tc.body, r.Status, r.Body)
		}
	}
}

// trailWorld is VAQ with one of each kind on its trail, in this order: a
// brief, a question the owner answered (relayed), an agent's call, a found
// ruling, and an open assumption; and a question still open, which isn't
// on the trail.
func trailWorld(t *testing.T) (*webtest.Env, map[string]string) {
	t.Helper()
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Storage"})
	a := agent(t, e)
	ids := map[string]string{}
	at(e, 5*time.Hour, func() {
		if _, err := e.Deps.Core.SaveBrief(bg, e.Deps.Actor.ID, p.ID, "A tracker.", 0); err != nil {
			t.Fatal(err)
		}
	})
	at(e, 4*time.Hour, func() {
		q := ask(t, e, a.ID, core.DecisionInput{ProjectID: p.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionQuestion, Question: "Which store?"})
		if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, q.ID, core.Answer{Text: "SQLite.", RelayedBy: a.ID, Words: "SQLite."}); err != nil {
			t.Fatal(err)
		}
		ids["decided"] = q.ID
	})
	ids["called"] = ruling(t, e, a.ID, p, "Which side?", 3*time.Hour).ID
	at(e, 2*time.Hour, func() {
		f, err := e.Deps.Core.RecordRuling(bg, a.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionRuling, Question: "Licence?",
			Basis: core.BasisFound, Source: "LICENSE"}, core.Answer{Text: "Apache 2.0"})
		if err != nil {
			t.Fatal(err)
		}
		ids["found"] = f.ID
	})
	at(e, time.Hour, func() {
		ids["assumed"] = ask(t, e, a.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion,
			Question: "Assumed: one file per project.", Basis: core.BasisAssumed, Source: "brief rev 1"}).ID
	})
	ids["open"] = ask(t, e, a.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Still open?"}).ID
	return e, ids
}

func TestAPITrail(t *testing.T) {
	e, ids := trailWorld(t)
	tok := e.Token(t)
	c := e.Client()
	var out []api.TrailEntry
	r := c.API("GET", "/api/v1/projects/vaq/trail", tok, nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	decode(t, r.Body, &out)
	var kinds []string
	for _, x := range out {
		kinds = append(kinds, x.Kind)
	}
	if strings.Join(kinds, " ") != "brief decided called decided assumed" {
		t.Fatalf("kinds %v", kinds)
	}
	if b := out[0]; b.Revision != 1 || b.By != "Owner" || b.Decision != "" {
		t.Errorf("brief %+v", b)
	}
	if d := out[1]; d.Decision != ids["decided"] || d.Answer != "SQLite." || d.AnsweredBy != "Owner" || d.RelayedBy != "claude" ||
		d.AskedBy != "claude" || len(d.Tickets) != 1 || d.Tickets[0] != "VAQ-1" || d.DecisionKind != "question" {
		t.Errorf("decided %+v", d)
	}
	if d := out[2]; d.Decision != ids["called"] || d.Answer != "Left" || d.AnsweredBy != "claude" {
		t.Errorf("called %+v", d)
	}
	if d := out[3]; d.Decision != ids["found"] || d.Basis != "found" || d.Source != "LICENSE" || d.Answer != "Apache 2.0" {
		t.Errorf("found %+v", d)
	}
	if d := out[4]; d.Decision != ids["assumed"] || d.Basis != "assumed" || d.Source != "brief rev 1" || d.Answer != "" {
		t.Errorf("assumed %+v", d)
	}
	for kind, want := range map[string]int{"decided": 2, "called": 1, "assumed": 1} {
		decode(t, c.API("GET", "/api/v1/projects/VAQ/trail?kind="+kind, tok, nil).Body, &out)
		if len(out) != want {
			t.Errorf("%s: %d entries, want %d", kind, len(out), want)
		}
		for _, x := range out {
			if x.Kind != kind {
				t.Errorf("%s: %+v", kind, x)
			}
		}
	}
	if r := c.API("GET", "/api/v1/projects/VAQ/trail?kind=brief", tok, nil); r.Status != 422 || !strings.Contains(r.Body, `"kind"`) {
		t.Errorf("%d %s", r.Status, r.Body)
	}
	if r := c.API("GET", "/api/v1/projects/NOPE/trail", tok, nil); r.Status != 404 {
		t.Errorf("%d %s", r.Status, r.Body)
	}
	// Once confirmed, the assumption is decided, keeping its basis; an
	// overruled call is decided too.
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, ids["assumed"], core.Answer{Option: "Confirm"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.AnswerDecision(bg, e.Deps.Actor.ID, ids["called"], core.Answer{Option: "Right"}); err != nil {
		t.Fatal(err)
	}
	decode(t, c.API("GET", "/api/v1/projects/VAQ/trail?kind=decided", tok, nil).Body, &out)
	if len(out) != 4 || out[3].Decision != ids["assumed"] || out[3].Basis != "assumed" || out[3].Answer != "Confirm" || out[2].Decision != ids["called"] {
		t.Fatalf("%+v", out)
	}
	// ?limit keeps the newest.
	decode(t, c.API("GET", "/api/v1/projects/VAQ/trail?limit=2", tok, nil).Body, &out)
	if len(out) != 2 || out[1].Decision != ids["assumed"] {
		t.Fatalf("%+v", out)
	}
}

// VAQ-345: an assumption never waits in the inbox's Decide or counts in
// the sidebar; its link opens the trail.
func TestAssumptionNotInInbox(t *testing.T) {
	e, ids := trailWorld(t)
	workflowOn(t, e)
	c := e.Client()
	page := c.Get("/inbox").Body
	decide := inboxGroup(page, "decide")
	contains(t, decide, `id="decision-`+ids["open"]+`"`)
	lacks(t, page, ids["assumed"])
	if groupCount(t, decide) != "1" {
		t.Fatalf("decide counts %s", groupCount(t, decide))
	}
	contains(t, sidebar(t, c.Get("/my").Body), `data-inbox-count`, ">1<")
	contains(t, c.Get("/inbox/count").Body, ">1<")
	r := c.Get("/decisions/" + ids["assumed"])
	if r.Status != http.StatusFound || r.Location != "/p/VAQ/trail?kind=assumed#decision-"+ids["assumed"] {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
}

// VAQ-345: the trail page lists each kind with its label, filters by
// kind, and answers an open assumption in place as the owner: Confirm,
// or Change with written text.
func TestTrailPage(t *testing.T) {
	e, ids := trailWorld(t)
	c := e.Client()
	page := c.Get("/p/VAQ/trail")
	if page.Status != 200 {
		t.Fatalf("%d", page.Status)
	}
	body := page.Body
	contains(t, body, `id="trail"`, `href="/p/VAQ/trail?kind=decided"`, `href="/p/VAQ/trail?kind=called"`, `href="/p/VAQ/trail?kind=assumed"`,
		"Revision 1 of the brief", `href="/p/VAQ/brief?revision=1"`,
		`href="/decisions/`+ids["decided"]+`"`, "Answered by Owner, relayed by claude",
		`href="/decisions/`+ids["called"]+`"`, "Called by claude",
		`href="/decisions/`+ids["found"]+`"`, "Found in LICENSE",
		`id="decision-`+ids["assumed"]+`"`, "Assumption", "data-assumption-confirm", "data-assumption-change", `value="/p/VAQ/trail"`)
	lacks(t, body, ids["open"], "Withdraw")
	// Oldest first.
	if i, j := strings.Index(body, "Revision 1 of the brief"), strings.Index(body, `id="decision-`+ids["assumed"]+`"`); i < 0 || j < i {
		t.Fatalf("not oldest first: %d %d", i, j)
	}
	// The Brief page links it, and so does the palette.
	contains(t, c.Get("/p/VAQ/brief").Body, `href="/p/VAQ/trail"`)
	contains(t, c.Get("/palette?project=VAQ").Body, "/p/VAQ/trail", "VAQ Trail")

	called := c.Get("/p/VAQ/trail?kind=called").Body
	contains(t, called, `href="/decisions/`+ids["called"]+`"`, `aria-current`)
	lacks(t, called, ids["decided"], ids["assumed"], "Revision 1 of the brief")
	contains(t, c.Get("/p/VAQ/trail?kind=nope").Body, "Revision 1 of the brief")

	// Confirm, as the owner, through the inbox's answer route.
	r := c.PostHX("/inbox/"+ids["assumed"]+"/answer", url.Values{"option": {"Confirm"}, "back": {"/p/VAQ/trail"}})
	if r.Status != 200 || strings.TrimSpace(r.Body) != "" {
		t.Fatalf("%d %q", r.Status, r.Body)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM decisions WHERE id = ? AND state = 'answered' AND answer = 'Confirm'
		AND answered_by = ? AND relayed_by IS NULL AND held = 0`, ids["assumed"], e.Deps.Actor.ID); n != 1 {
		t.Fatal("not confirmed by the owner")
	}
	body = c.Get("/p/VAQ/trail").Body
	lacks(t, body, "data-assumption-confirm")
	contains(t, body, "Confirmed", "Assumed by claude, answered by Owner")

	// Change: written text, without htmx back to the trail.
	ch := ask(t, e, agent(t, e).ID, core.DecisionInput{ProjectID: mustProject(t, e).ID, Kind: core.DecisionQuestion, Question: "Assumed: dark mode first.", Basis: core.BasisAssumed})
	r = c.Post("/inbox/"+ch.ID+"/answer", url.Values{"text": {"Light first."}, "back": {"/p/VAQ/trail"}})
	if r.Status != http.StatusSeeOther || r.Location != "/p/VAQ/trail" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM decisions WHERE id = ? AND answer = 'Light first.'`, ch.ID); n != 1 {
		t.Fatal("not changed")
	}
}

func TestTrailPageEmpty(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	contains(t, e.Client().Get("/p/VAQ/trail").Body, "Nothing on the trail yet.")
	contains(t, e.Client().Get("/p/VAQ/trail?kind=assumed").Body, "No assumptions wait to be confirmed.")
}
