package handlers_test

import (
	"html"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/handlers"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// threeCriteria has two line criteria and a Given/When/Then one.
const threeCriteria = "Export the project.\n\n## Acceptance criteria\n\n- Exports include attachments\n- Imports keep ids\n- Archive is complete\n  Given a ticket with two attachments\n  When the owner exports\n  Then the archive holds both files\n"

// plain is body with its entities read back, so copy with an apostrophe
// can be matched as written.
func plain(body string) string { return html.UnescapeString(body) }

// criteriaPart is the page's #criteria part.
func criteriaPart(t *testing.T, page string) string {
	t.Helper()
	before, _, ok := strings.Cut(page, `id="criteria"`)
	if !ok {
		t.Fatalf("no criteria part in %s", page)
	}
	start := strings.LastIndex(before, "<div")
	depth, j := 0, start
	for j < len(page) {
		switch {
		case strings.HasPrefix(page[j:], "<div"):
			depth++
			j += 4
		case strings.HasPrefix(page[j:], "</div>"):
			depth--
			j += 6
			if depth == 0 {
				return page[start:j]
			}
		default:
			j++
		}
	}
	t.Fatalf("criteria part not closed")
	return ""
}

// rowOf is criterion key's row in part.
func rowOf(t *testing.T, part, key string) string {
	t.Helper()
	i := strings.Index(part, `data-criterion="`+key+`"`)
	if i < 0 {
		t.Fatalf("no row %s in %s", key, part)
	}
	rest := part[i:]
	if next := strings.Index(rest[1:], `data-criterion="`); next >= 0 {
		rest = rest[:next+1]
	}
	return rest
}

func TestTicketPageCriteria(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Export", Body: threeCriteria})
	ticket(t, e, p, core.TicketInput{Title: "Plain", Body: "No list here."})
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, tk.ID, 1, core.CriterionMet, nil, "Checked by hand."); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, tk.ID, 2, core.CriterionWaived, nil, "Not needed now."); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	page := c.Get("/t/VAQ-1").Body
	part := criteriaPart(t, page)
	contains(t, part, "Acceptance criteria", "2 of 3 met or waived", `data-live`, `hx-get="/t/VAQ-1/criteria"`, `hx-trigger="vq:change"`)
	// No repository: the page checks the evidence itself; nothing loads.
	lacks(t, part, "load")

	met := rowOf(t, part, "AC-1")
	contains(t, met, `data-state="met"`, "Exports include attachments", "Met", "Checked by hand.", "Note", "Reopen", "Waive")
	lacks(t, met, "Mark met")
	waived := rowOf(t, part, "AC-2")
	contains(t, waived, `data-state="waived"`, "Imports keep ids", "Waived", "Not needed now.", "Reopen", "Mark met")
	lacks(t, waived, ">Waive<")
	open := rowOf(t, part, "AC-3")
	contains(t, open, `data-state="open"`, "Archive is complete", "Given a ticket with two attachments", "When the owner exports", "Then the archive holds both files",
		"Mark met", "Waive", `action="/t/VAQ-1/criteria/3"`, `name="kind"`, `name="target"`, `name="note"`)
	lacks(t, open, "Reopen")
	// A met criterion is never drawn as done (V-R8).
	lacks(t, part, "text-ok", "bg-ok")

	// A ticket with no criteria has the part, empty and not live.
	plainPart := criteriaPart(t, c.Get("/t/VAQ-2").Body)
	lacks(t, plainPart, "data-criterion=", "data-live", "Acceptance criteria")

	// The fragment the live part reads is the same part.
	frag := c.GetHX("/t/VAQ-1/criteria")
	if frag.Status != 200 {
		t.Fatalf("fragment: %d", frag.Status)
	}
	contains(t, frag.Body, `id="criteria"`, `data-criterion="AC-3"`, "2 of 3 met")
	contains(t, criteriaPart(t, c.GetHX("/t/VAQ-2/criteria").Body), `id="criteria"`)

	// With none waived, the count says only met (VAQ-338).
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, tk.ID, 2, core.CriterionOpen, nil, ""); err != nil {
		t.Fatal(err)
	}
	part = criteriaPart(t, c.Get("/t/VAQ-1").Body)
	contains(t, part, "1 of 3 met")
	lacks(t, part, "or waived")
}

// With a repository the page runs no git: a test's or commit's check
// reads "Checking…" and the part asks for itself on load; the fragment
// checks against main.
func TestTicketPageCriteriaChecksLoadLazily(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	repo := gittest.Repo(t)
	repo.WriteCommit("a.md", "a", "first")
	path := repo.Dir
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{RepoPath: &path}); err != nil {
		t.Fatal(err)
	}
	tk := ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
	ev := []core.Evidence{{Kind: core.EvidenceTest, Target: "x_test.go:TestExport"}}
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, tk.ID, 1, core.CriterionMet, ev, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, tk.ID, 2, core.CriterionMet, nil, "By hand."); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	rec := gittest.Record(e.Deps.Git)
	part := criteriaPart(t, c.Get("/t/VAQ-1").Body)
	if n := len(rec.Calls()); n != 0 {
		t.Fatalf("the page ran %d git commands", n)
	}
	contains(t, part, `hx-trigger="load, vq:change delay:1s"`, "x_test.go:TestExport", "Checking…", "By hand.")

	frag := c.GetHX("/t/VAQ-1/criteria").Body
	contains(t, frag, "Not on main yet.", `hx-trigger="vq:change delay:1s"`)
	lacks(t, frag, "Checking…")
	repo.WriteCommit("x_test.go", "package x\n\nfunc TestExport(t *testing.T) {}\n", "test (VAQ-1)")
	frag = c.GetHX("/t/VAQ-1/criteria").Body
	lacks(t, frag, "Not on main yet.")
	contains(t, rowOf(t, frag, "AC-1"), "Checked")
}

// VAQ-334: a part the busy repository left unchecked asks once more a
// moment later; the retry's answer doesn't, busy or not. A part with no
// test or commit reads no git, so its live re-reads aren't debounced.
func TestTicketCriteriaBusyRetriesOnce(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	repo := gittest.Repo(t)
	repo.WriteCommit("a.md", "a", "first")
	path := repo.Dir
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{RepoPath: &path}); err != nil {
		t.Fatal(err)
	}
	tk := ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
	ev := []core.Evidence{{Kind: core.EvidenceTest, Target: "x_test.go:TestExport"}}
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, tk.ID, 1, core.CriterionMet, ev, ""); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	e.Deps.GitGate = handlers.NewGitGate(0)
	e.Rebuild()
	frag := c.GetHX("/t/VAQ-1/criteria").Body
	contains(t, frag, "The repository is busy.", `hx-get="/t/VAQ-1/criteria?retry=1"`, `hx-trigger="vq:change delay:1s"`, "data-vq-retry")
	frag = c.GetHX("/t/VAQ-1/criteria?retry=1").Body
	contains(t, frag, "The repository is busy.", `hx-get="/t/VAQ-1/criteria"`, `hx-trigger="vq:change delay:1s"`)
	lacks(t, frag, "data-vq-retry", "retry=1")
	e.Deps.GitGate = handlers.NewGitGate(handlers.MaxGitBatches)
	e.Rebuild()
	frag = c.GetHX("/t/VAQ-1/criteria").Body
	lacks(t, frag, "The repository is busy.", "data-vq-retry", "retry=1")

	other := ticket(t, e, p, core.TicketInput{Title: "Notes only", Body: twoCriteria})
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, other.ID, 1, core.CriterionMet, nil, "By hand."); err != nil {
		t.Fatal(err)
	}
	contains(t, c.GetHX("/t/VAQ-2/criteria").Body, `hx-trigger="vq:change"`)
}

// The forms: Mark met (a test, commit, review or note), Reopen, Waive with
// a note. Refusals come back as error toasts on the ticket.
func TestCriteriaFormRefusals(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
	c := e.Client()
	post := func(n string, f url.Values) string {
		t.Helper()
		r := c.Post("/t/VAQ-1/criteria/"+n, f)
		if r.Status != 303 || r.Location != "/t/VAQ-1#criteria" {
			t.Fatalf("%s %v: %d %q", n, f, r.Status, r.Location)
		}
		return plain(c.Follow(r).Body)
	}
	contains(t, post("1", url.Values{"state": {"met"}, "kind": {"test"}, "target": {" "}}), "Add evidence: a test, a commit, a review or a note.")
	contains(t, post("1", url.Values{"state": {"met"}, "kind": {"commit"}, "target": {"nothex"}}), "Give a commit as 7 to 40 hex characters.")
	contains(t, post("2", url.Values{"state": {"waived"}, "note": {""}}), "Say why in a note.")
	contains(t, post("9", url.Values{"state": {"open"}}), "No criterion AC-9 on VAQ-1.")
	contains(t, post("x", url.Values{"state": {"open"}}), "No criterion x on VAQ-1.")
	part := criteriaPart(t, c.Get("/t/VAQ-1").Body)
	contains(t, rowOf(t, part, "AC-1"), `data-state="open"`)
	contains(t, rowOf(t, part, "AC-2"), `data-state="open"`)

	page := post("1", url.Values{"state": {"met"}, "kind": {"note"}, "target": {"Seen it work."}})
	contains(t, page, "AC-1 marked met.")
	contains(t, rowOf(t, criteriaPart(t, page), "AC-1"), `data-state="met"`, "Seen it work.")
	page = post("1", url.Values{"state": {"open"}})
	contains(t, page, "AC-1 reopened.")
	contains(t, rowOf(t, criteriaPart(t, page), "AC-1"), `data-state="open"`)
	page = post("2", url.Values{"state": {"waived"}, "note": {"Not this release."}})
	contains(t, page, "AC-2 waived.")
	contains(t, rowOf(t, criteriaPart(t, page), "AC-2"), `data-state="waived"`, "Not this release.")
	page = post("1", url.Values{"state": {"met"}, "kind": {"test"}, "target": {"x_test.go:TestExport"}})
	contains(t, rowOf(t, criteriaPart(t, page), "AC-1"), "x_test.go:TestExport", "No repository set.")
}

// A web move into review or done with criteria open goes through with the
// warning as a toast: the status field, a board drop and the bulk bar.
func TestWebMoveWarnsOnOpenCriteria(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Export", Body: twoCriteria})
	c := e.Client()
	const warn = "2 of 2 acceptance criteria aren't met."
	version := func() string {
		t.Helper()
		now, err := e.Deps.R.GetTicket(bg, tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.FormatInt(now.Version, 10)
	}

	// The status field, with htmx and without.
	r := c.PostHX("/t/VAQ-1/fields", url.Values{"status": {statusID(t, e, "In review")}, "version": {version()}})
	if r.Status != 200 || !strings.Contains(r.Header.Get("HX-Trigger"), warn) {
		t.Fatalf("field: %d %q", r.Status, r.Header.Get("HX-Trigger"))
	}
	r = c.Post("/t/VAQ-1/fields", url.Values{"status": {statusID(t, e, "Done")}, "version": {version()}})
	contains(t, plain(c.Follow(r).Body), warn)
	// Back to todo: no warning.
	r = c.PostHX("/t/VAQ-1/fields", url.Values{"status": {statusID(t, e, "Todo")}, "version": {version()}})
	if strings.Contains(r.Header.Get("HX-Trigger"), "acceptance") {
		t.Fatalf("todo warns: %q", r.Header.Get("HX-Trigger"))
	}

	// A board drop.
	r = c.PostHX("/t/VAQ-1/move", url.Values{"status": {statusID(t, e, "In review")}})
	if r.Status != 200 || !strings.Contains(r.Header.Get("HX-Trigger"), warn) {
		t.Fatalf("drop: %d %q", r.Status, r.Header.Get("HX-Trigger"))
	}
	r = c.Post("/t/VAQ-1/move", url.Values{"status": {statusID(t, e, "Todo")}})
	if r.Status != 303 {
		t.Fatalf("drop back: %d", r.Status)
	}
	r = c.Post("/t/VAQ-1/move", url.Values{"status": {statusID(t, e, "Done")}})
	contains(t, plain(c.Follow(r).Body), warn)

	// The bulk bar.
	if _, err := e.Deps.Core.MoveTicket(bg, e.Deps.Actor.ID, tk.ID, statusID(t, e, "Todo"), "", ""); err != nil {
		t.Fatal(err)
	}
	now, err := e.Deps.R.GetTicket(bg, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	r = c.PostHX("/tickets/bulk", bulkForm("status:In review", now))
	if !strings.Contains(r.Header.Get("HX-Trigger"), warn) {
		t.Fatalf("bulk: %q", r.Header.Get("HX-Trigger"))
	}
}

// The board's card and the list's row show how many criteria are met or
// waived; a ticket with none shows nothing.
func TestCardShowsCriteriaCount(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Export", Body: threeCriteria})
	ticket(t, e, p, core.TicketInput{Title: "Plain"})
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, tk.ID, 1, core.CriterionMet, nil, "Done by hand."); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	for _, path := range []string{"/p/VAQ/board", "/p/VAQ/list"} {
		body := c.Get(path).Body
		if n := strings.Count(body, "data-card-criteria"); n != 1 {
			t.Fatalf("%s: %d counts", path, n)
		}
		contains(t, body, `aria-label="1 of 3 acceptance criteria met or waived"`, "1/3")
	}
	ticket(t, e, p, core.TicketInput{Title: "One", Body: "## Acceptance criteria\n\n- Works\n"})
	contains(t, c.Get("/p/VAQ/board").Body, `aria-label="0 of 1 acceptance criterion met or waived"`, "0/1")
}

// mergeAsk asks for run name's merge approval.
func mergeAsk(t *testing.T, c *webtest.Client, tok, name string) {
	t.Helper()
	if r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": name, "question": "Merge " + name + "?"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

// criteriaRunWorld is runsWorld with VAQ-1 carrying two criteria (one
// met) and VAQ-2 carrying one, met; run-m holds both.
func criteriaRunWorld(t *testing.T) (*webtest.Env, *webtest.Client, string) {
	t.Helper()
	e, c, tok, _ := runsWorld(t)
	p := mustProject(t, e)
	one, err := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: p.ID, Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r := c.API("PATCH", "/api/v1/tickets/VAQ-1", tok, map[string]any{"body": twoCriteria}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, one.ID, 2, core.CriterionMet, nil, "By hand."); err != nil {
		t.Fatal(err)
	}
	two := ticket(t, e, p, core.TicketInput{Title: "Second", Body: "## Acceptance criteria\n\n- Works\n"})
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, two.ID, 1, core.CriterionMet, nil, "By hand."); err != nil {
		t.Fatal(err)
	}
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-m", "tickets": []string{"VAQ-1", "VAQ-2"}}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	return e, c, tok
}

// The merge approval's card names each run ticket with criteria open, the
// key linking it; tickets with all met say nothing.
func TestMergeCardListsOpenCriteria(t *testing.T) {
	e, c, tok := criteriaRunWorld(t)
	mergeAsk(t, c, tok, "run-m")
	body := plain(c.Get("/inbox").Body)
	contains(t, body, `data-run-criteria`, `href="/t/VAQ-1"`, ">VAQ-1</a>: 1 of 2 acceptance criteria isn't met.")
	lacks(t, body, "VAQ-2</a>: ")

	// All met: the lines go.
	p := mustProject(t, e)
	one, err := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: p.ID, Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.SetCriterion(bg, e.Deps.Actor.ID, one.ID, 1, core.CriterionMet, nil, "By hand."); err != nil {
		t.Fatal(err)
	}
	lacks(t, c.Get("/inbox").Body, "data-run-criteria")
}

// The run page's ticket list carries the same lines, from one read, and
// its open merge approval's card doesn't draw them again (VAQ-335); the
// inbox's card keeps them.
func TestRunPageListsOpenCriteria(t *testing.T) {
	_, c, tok := criteriaRunWorld(t)
	body := plain(c.Get("/p/VAQ/runs/run-m").Body)
	contains(t, body, "data-run-criteria", ">VAQ-1</a>: 1 of 2 acceptance criteria isn't met.")
	if n := strings.Count(body, "data-run-criteria"); n != 1 {
		t.Fatalf("%d lines, want 1", n)
	}
	mergeAsk(t, c, tok, "run-m")
	body = plain(c.Get("/p/VAQ/runs/run-m").Body)
	contains(t, body, "data-decision")
	if n := strings.Count(body, "data-run-criteria"); n != 1 {
		t.Fatalf("with the merge card: %d lists, want 1", n)
	}
	contains(t, plain(c.Get("/inbox").Body), "data-run-criteria")
}
