package handlers_test

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

func ticket(t *testing.T, e *webtest.Env, p gen.Project, in core.TicketInput) gen.Ticket {
	t.Helper()
	tk, err := e.Deps.Core.CreateTicket(bg, e.Deps.Actor.ID, p.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func lacks(t *testing.T, body string, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(body, b) {
			t.Errorf("page has %q", b)
		}
	}
}

func TestCreateTicketFlow(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	contains(t, c.Get("/p/VAQ/new").Body, `name="title"`, `name="tags"`, "Todo", "No priority")
	r := c.Post("/p/VAQ/tickets", url.Values{"title": {"Fix the gate"}, "body": {"Some **bold** text."}, "priority": {"2"}, "tags": {"ui, bug"}})
	if r.Status != 303 || r.Location != "/t/VAQ-1" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Ticket VAQ-1 created.", "Fix the gate", "<strong>bold</strong>", "High", "ui", "bug", "Todo")
}

func TestCreateTicketInvalid(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	r := e.Client().Post("/p/VAQ/tickets", url.Values{"title": {" "}, "body": {"keep me"}, "tags": {"kept-tag"}})
	if r.Status != 422 {
		t.Fatal(r.Status)
	}
	contains(t, r.Body, "Enter a title.", "keep me", `value="kept-tag"`)
}

func TestSubTicketFromParent(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Epic"})
	c := e.Client()
	contains(t, c.Get("/p/VAQ/new?parent=VAQ-1").Body, `value="VAQ-1"`)
	r := c.Post("/p/VAQ/tickets", url.Values{"title": {"Child"}, "parent": {"vaq-1"}})
	if r.Status != 303 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, c.Follow(r).Body, `href="/t/VAQ-1"`, "Epic")
	contains(t, c.Get("/t/VAQ-1").Body, "Sub-tickets", `href="/t/VAQ-2"`, "Child", `href="/p/VAQ/new?parent=VAQ-1"`)
}

// Review Focus 4
func TestTicketKeyCanonicalRedirect(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	c := e.Client()
	for in, want := range map[string]string{"/t/vaq-1": "/t/VAQ-1", "/t/VAQ-001": "/t/VAQ-1", "/t/vaq-01/edit": "/t/VAQ-1/edit"} {
		if r := c.Get(in); r.Status != 301 || r.Location != want {
			t.Errorf("%s → %d %q", in, r.Status, r.Location)
		}
	}
}

// Review Focus 4
func TestUnknownTicketRedirects(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	for path, msg := range map[string]string{
		"/t/VAQ-99999": "No ticket VAQ-99999.",
		"/t/NOPE-1":    "No ticket NOPE-1.",
		"/t/nonsense":  "That isn&#39;t a ticket key.",
	} {
		r := c.Get(path)
		if r.Status != 303 || r.Location != "/" {
			t.Fatalf("%s → %d %q", path, r.Status, r.Location)
		}
		contains(t, c.Follow(r).Body, msg)
	}
}

func TestParentErrorsShownOnForm(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	one := ticket(t, e, p, core.TicketInput{Title: "One"})
	ticket(t, e, p, core.TicketInput{Title: "Two", ParentID: one.ID})
	c := e.Client()
	for parent, msg := range map[string]string{
		"VAQ-2":   "That ticket is a sub-ticket of this one.",
		"VAQ-50":  "No ticket VAQ-50.",
		"garbage": "That isn&#39;t a ticket key.",
	} {
		r := c.Post("/t/VAQ-1", url.Values{"title": {"One"}, "parent": {parent}})
		if r.Status != 422 {
			t.Fatalf("%s: %d", parent, r.Status)
		}
		contains(t, r.Body, msg, `value="`+parent+`"`)
	}
}

func TestEditTicket(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Old title", Tags: []string{"ui"}})
	ss := statuses(t, e, p)
	c := e.Client()
	contains(t, c.Get("/t/VAQ-1/edit").Body, `value="Old title"`, `value="ui"`)
	r := c.Post("/t/VAQ-1", url.Values{"title": {"New title"}, "status": {ss[2].ID}, "tags": {"ui"}})
	if r.Status != 303 || r.Location != "/t/VAQ-1" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	page := c.Follow(r).Body
	contains(t, page, "Ticket saved.", "New title", "In progress", "changed the title and status of VAQ-1")
	// A status-only change reads as a move.
	r = c.Post("/t/VAQ-1", url.Values{"title": {"New title"}, "status": {ss[4].ID}, "tags": {"ui"}})
	contains(t, c.Follow(r).Body, "moved VAQ-1 from In progress to Done")
}

func TestCommentLifecycle(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	c := e.Client()
	r := c.Post("/t/VAQ-1/comments", url.Values{"body": {"First *thoughts*."}})
	contains(t, c.Follow(r).Body, "Comment added.", "<em>thoughts</em>")
	tk, _ := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: mustProject(t, e).ID, Number: 1})
	cs, _ := e.Deps.R.ListComments(bg, tk.ID)
	contains(t, c.Get("/t/VAQ-1?edit="+cs[0].ID).Body, "First *thoughts*.</textarea>")
	r = c.Post("/t/VAQ-1/comments/"+cs[0].ID, url.Values{"body": {"Second thoughts."}})
	contains(t, c.Follow(r).Body, "Comment saved.", "Second thoughts.")
	r = c.Post("/t/VAQ-1/comments/"+cs[0].ID+"/delete", nil)
	page := c.Follow(r).Body
	contains(t, page, "Comment deleted.")
	lacks(t, page, "Second thoughts.")
	if r := c.Post("/t/VAQ-1/comments", url.Values{"body": {" "}}); r.Status != 422 || !strings.Contains(r.Body, "Write a comment.") {
		t.Fatalf("%d", r.Status)
	}
}

func mustProject(t *testing.T, e *webtest.Env) gen.Project {
	t.Helper()
	p, err := e.Deps.R.GetProjectByKey(bg, "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLinkLifecycle(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "One"})
	ticket(t, e, p, core.TicketInput{Title: "Two"})
	c := e.Client()
	r := c.Post("/t/VAQ-1/links", url.Values{"kind": {"blocks"}, "to": {"vaq-2"}})
	contains(t, c.Follow(r).Body, "Link added.", "Blocks", `href="/t/VAQ-2"`)
	contains(t, c.Get("/t/VAQ-2").Body, "Blocked by", `href="/t/VAQ-1"`)
	bad := c.Post("/t/VAQ-1/links", url.Values{"kind": {"blocks"}, "to": {"VAQ-77"}})
	if bad.Status != 422 {
		t.Fatal(bad.Status)
	}
	contains(t, bad.Body, "No ticket VAQ-77.", `value="VAQ-77"`)
	one, _ := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: p.ID, Number: 1})
	ls, _ := e.Deps.R.ListLinksFrom(bg, one.ID)
	r = c.Post("/t/VAQ-1/links/"+ls[0].ID+"/delete", nil)
	page := c.Follow(r).Body
	contains(t, page, "Link removed.")
	lacks(t, page, "Blocked by")
}

// Review Focus 3, through the page.
func TestTicketBodyRenderedSafely(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "x", Body: "<script>alert(1)</script> [x](javascript:alert(2))"})
	page := e.Client().Get("/t/VAQ-1").Body
	lacks(t, page, "<script>alert", `href="javascript:`)
	contains(t, page, "&lt;script&gt;")
}

// Review Focus 1 in the browser: a save from a form opened before someone
// else's change is refused and keeps what was typed.
func TestEditFormConflict(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "Original"})
	c := e.Client()
	contains(t, c.Get("/t/VAQ-1/edit").Body, `name="version" value="1"`)
	if r := c.Post("/t/VAQ-1", url.Values{"title": {"Agent's title"}, "version": {"1"}}); r.Status != 303 {
		t.Fatalf("first save: %d", r.Status)
	}
	r := c.Post("/t/VAQ-1", url.Values{"title": {"My title"}, "version": {"1"}})
	if r.Status != 409 {
		t.Fatalf("stale save: %d", r.Status)
	}
	contains(t, r.Body, "VAQ-1 changed since you opened this form.", `value="My title"`, `name="version" value="2"`)
	if r := c.Post("/t/VAQ-1", url.Values{"title": {"My title"}, "version": {"2"}}); r.Status != 303 {
		t.Fatalf("deliberate overwrite: %d", r.Status)
	}
}

// A field error keeps the version the form was opened at, so the next save
// is still checked.
func TestEditFormKeepsVersionOnFieldError(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "Original"})
	c := e.Client()
	r := c.Post("/t/VAQ-1", url.Values{"title": {"Mine"}, "parent": {"garbage"}, "version": {"1"}})
	if r.Status != 422 || !strings.Contains(r.Body, `name="version" value="1"`) {
		t.Fatalf("%d: version lost", r.Status)
	}
}

// The blocked ticket's history says it became blocked, from its own side.
func TestTicketHistoryShowsLinkOnBothTickets(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	a := ticket(t, e, p, core.TicketInput{Title: "Blocker"})
	ticket(t, e, p, core.TicketInput{Title: "Blocked"})
	if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, a.ID, "blocks", core.TicketKey{Project: "VAQ", Number: 2}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	// The other ticket is named by its current key, linked (VAQ-47).
	contains(t, c.Get("/t/VAQ-1").Body, `marked this ticket as blocking <a href="/t/VAQ-2"`)
	contains(t, c.Get("/t/VAQ-2").Body, `marked <a href="/t/VAQ-1" class="hover:text-accent hover:underline">VAQ-1</a> as blocking this ticket`)
}

// dbCount reads one number from the database, for no-write assertions.
func dbCount(t *testing.T, e *webtest.Env, q string, args ...any) int {
	t.Helper()
	var n int
	if err := e.Deps.DB.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A post from another site to a route that changes things is refused and
// writes nothing: no event, no comment, no new version.
func TestCrossSitePostWritesNothing(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "Original"})
	c := e.Client()
	events := dbCount(t, e, `SELECT count(*) FROM events`)
	for path, form := range map[string]url.Values{
		"/t/VAQ-1/comments": {"body": {"planted"}},
		"/t/VAQ-1":          {"title": {"Hijacked"}},
		"/p/VAQ/tickets":    {"title": {"Planted ticket"}},
		"/p/VAQ/delete":     {"confirm": {"VAQ"}},
	} {
		if r := c.PostCrossSite(path, form); r.Status != 403 {
			t.Errorf("%s: %d, want 403", path, r.Status)
		}
	}
	if n := dbCount(t, e, `SELECT count(*) FROM events`); n != events {
		t.Errorf("events %d, had %d", n, events)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM comments`); n != 0 {
		t.Errorf("%d comments", n)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM tickets WHERE title = 'Original' AND version = 1`); n != 1 {
		t.Error("the ticket changed")
	}
	if n := dbCount(t, e, `SELECT count(*) FROM tickets`); n != 1 {
		t.Errorf("%d tickets", n)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM projects`); n != 1 {
		t.Errorf("%d projects", n)
	}
}

// Hostile Markdown in a comment is neutralised on the ticket page itself.
func TestCommentMarkdownRenderedSafely(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	c := e.Client()
	body := "<script>alert(1)</script> [x](javascript:alert(2)) <img src=x onerror=alert(3)> ![p](https://tracker.example/p.png) <a href=\"javascript:alert(4)\">y</a>"
	if r := c.Post("/t/VAQ-1/comments", url.Values{"body": {body}}); r.Status != 303 {
		t.Fatal(r.Status)
	}
	page := c.Get("/t/VAQ-1").Body
	lacks(t, page, "<script>alert", `href="javascript:`, "<img src=x", `src="https://tracker.example`)
	// Raw HTML shows as text, so the attribute text is there but inert.
	contains(t, page, "&lt;script&gt;", "&lt;img src=x onerror")
}

var (
	fieldRe    = regexp.MustCompile(`data-field="([a-z]+)"`)
	tagRe      = regexp.MustCompile(`<[^>]*>`)
	spacesRe   = regexp.MustCompile(`\s+`)
	moreMenuRe = regexp.MustCompile(`(?s)<details data-menu="ticket-more".*?</details>`)
)

// text is markup's text: tags dropped, white space folded.
func text(markup string) string {
	return strings.TrimSpace(spacesRe.ReplaceAllString(tagRe.ReplaceAllString(markup, " "), " "))
}

// tabText is the text of the tab button for the panel name.
func tabText(t *testing.T, page, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<button[^>]*data-tab="` + name + `"[^>]*>(.*?)</button>`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no %s tab", name)
	}
	return text(m[1])
}

// panel is the markup of the tab panel name, up to the next panel or the
// end of its tab group.
func panel(t *testing.T, page, name string) string {
	t.Helper()
	i := strings.Index(page, `data-tab-panel="`+name+`"`)
	if i < 0 {
		t.Fatalf("no %s panel", name)
	}
	rest := page[i+1:]
	if j := strings.Index(rest, "data-tab-panel="); j >= 0 {
		rest = rest[:j]
	}
	if j := strings.Index(rest, `data-tab-group-end`); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// The ticket page is one document (VAQ-173): the field bar under the title,
// in order, with labels; Tier only with the workflow on; an unset field
// dashed; no side panel; Move to project in the "…" menu.
func TestTicketPageLayout(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Epic"})
	ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: ticketByKey(t, e, "VAQ-1").ID, Tags: []string{"ui"}, Priority: 2})
	if _, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	page := c.Get("/t/VAQ-2").Body
	contains(t, page, `id="ticket-head"`, `id="ticket-doc"`, `id="ticket-talk"`, "data-field-bar")
	lacks(t, page, "<aside", "Tier")
	var fields []string
	for _, m := range fieldRe.FindAllStringSubmatch(page, -1) {
		fields = append(fields, m[1])
	}
	if got := strings.Join(fields, " "); got != "status priority assignee parent milestone tags" {
		t.Fatalf("fields %q", got)
	}
	bar := text(page[strings.Index(page, "data-field-bar"):strings.Index(page, `data-field-bar-end`)])
	for _, want := range []string{"Status Todo", "Priority High", "Assignee + Assignee", "Parent VAQ-1", "Milestone + Milestone", "Tags ui"} {
		if !strings.Contains(bar, want) {
			t.Errorf("field bar %q lacks %q", bar, want)
		}
	}
	// A sub-ticket moves with its parent: the menu says so.
	menu := moreMenuRe.FindString(page)
	contains(t, menu, "Copy link", "data-copy-link", "data-move-project", "Move its parent, or detach it first.")
	// A top-level ticket's menu holds the move form, behind the confirm.
	page = c.Get("/t/VAQ-1").Body
	menu = moreMenuRe.FindString(page)
	contains(t, menu, `action="/t/VAQ-1/move-to"`, "data-confirm", "OTH · Other")
	if n := strings.Count(page, "data-move-project"); n != 1 {
		t.Fatalf("%d move forms, want the menu's one", n)
	}
	contains(t, text(page[strings.Index(page, "data-field-bar"):strings.Index(page, `data-field-bar-end`)]), "Parent + Parent", "Tags + Tags", "Priority + Priority")

	// The workflow on adds Tier, last, with the model under it.
	workflowOn(t, e)
	tier, model := "light", "m-1"
	if _, err := e.Deps.Core.PatchTicket(bg, e.Deps.Actor.ID, ticketByKey(t, e, "VAQ-1").ID, core.TicketPatch{Tier: &tier, Model: &model}, 0); err != nil {
		t.Fatal(err)
	}
	page = c.Get("/t/VAQ-1").Body
	fields = nil
	for _, m := range fieldRe.FindAllStringSubmatch(page, -1) {
		fields = append(fields, m[1])
	}
	if got := strings.Join(fields, " "); got != "status priority assignee parent milestone tags tier" {
		t.Fatalf("fields with the workflow on %q", got)
	}
	contains(t, text(page[strings.Index(page, "data-field-bar"):strings.Index(page, `data-field-bar-end`)]), "Tier Light m-1")
}

func ticketByKey(t *testing.T, e *webtest.Env, key string) gen.Ticket {
	t.Helper()
	k, _ := core.ParseTicketKey(key)
	tk, _, err := e.Deps.Core.ResolveTicket(bg, e.Deps.R, k)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// The work log (VAQ-182) is its own tab, counted; its newest entry is one
// line above the comments, linking the tab.
func TestTicketPageWorkLog(t *testing.T) {
	e := webtest.New(t)
	at := nowClock(e)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Logged"})
	c := e.Client()

	page := c.Get("/t/VAQ-1").Body
	lacks(t, page, "data-latest-work")
	if got := tabText(t, page, "work-log"); got != "Work log" {
		t.Fatalf("empty tab reads %q", got)
	}
	contains(t, panel(t, page, "work-log"), "No work logged yet.")

	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"Read the spec", "Wrote the **schema**", "e2e green, opening for review\n\nDetails below."} {
		*at = at.Add(time.Minute)
		if _, err := e.Deps.Core.AddWorkLog(bg, agent.ID, tk.ID, body); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, tk.ID, "A question"); err != nil {
		t.Fatal(err)
	}
	page = c.Get("/t/VAQ-1").Body
	if got := tabText(t, page, "work-log"); got != "Work log 3" {
		t.Fatalf("tab reads %q, want Work log 3", got)
	}
	if got := tabText(t, page, "comments"); got != "Comments 1" {
		t.Fatalf("comments tab reads %q", got)
	}
	comments := panel(t, page, "comments")
	latest, question := strings.Index(comments, "data-latest-work"), strings.Index(comments, "A question")
	if latest < 0 || question < 0 || latest > question {
		t.Fatalf("the latest line at %d, the comment at %d", latest, question)
	}
	line := comments[latest:question]
	contains(t, line, `href="#work-log"`, "claude", "e2e green, opening for review")
	lacks(t, line, "Details below.")
	log := panel(t, page, "work-log")
	lacks(t, log, "No work logged yet.")
	contains(t, log, "Read the spec", "Wrote the <strong>schema</strong>", "Details below.")
	if a, b := strings.Index(log, "e2e green"), strings.Index(log, "Read the spec"); a > b {
		t.Fatal("the work log isn't newest first")
	}
	// History folds the three entries into one line.
	contains(t, panel(t, page, "history"), "logged 3 entries on VAQ-1")
	contains(t, c.Get("/activity").Body, "logged 3 entries on VAQ-1")
}

// A tab with something counts it; one with nothing has no count and its
// empty state.
func TestTicketPageTabCounts(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Counted"})
	for _, u := range []string{"https://example.com/spec", "https://example.com/design"} {
		if _, err := e.Deps.Core.AddRef(bg, e.Deps.Actor.ID, tk.ID, core.RefInput{Kind: "spec", Target: u}); err != nil {
			t.Fatal(err)
		}
	}
	c := e.Client()
	page := c.Get("/t/VAQ-1").Body
	if got := tabText(t, page, "references"); got != "References 2" {
		t.Errorf("references tab %q", got)
	}
	if got := tabText(t, page, "links"); got != "Links" {
		t.Errorf("links tab %q", got)
	}
	contains(t, panel(t, page, "links"), "No links yet.")
	if got := tabText(t, page, "plan"); got != "Plan" {
		t.Errorf("plan tab without a plan %q", got)
	}
	contains(t, panel(t, page, "plan"), "No plan yet.")
	if got := tabText(t, page, "description"); got != "Description" {
		t.Errorf("description tab %q", got)
	}
	if _, err := e.Deps.Core.SavePlan(bg, e.Deps.Actor.ID, tk.ID, "First", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.SavePlan(bg, e.Deps.Actor.ID, tk.ID, "Second", 1); err != nil {
		t.Fatal(err)
	}
	ticket(t, e, p, core.TicketInput{Title: "Other"})
	if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, tk.ID, "relates", core.TicketKey{Project: "VAQ", Number: 2}); err != nil {
		t.Fatal(err)
	}
	page = c.Get("/t/VAQ-1").Body
	if got := tabText(t, page, "plan"); got != "Plan · rev 2" {
		t.Errorf("plan tab %q", got)
	}
	lacks(t, panel(t, page, "plan"), "No plan yet.")
	if got := tabText(t, page, "links"); got != "Links 1" {
		t.Errorf("links tab %q", got)
	}
	lacks(t, panel(t, page, "links"), "No links yet.")
	contains(t, page, `role="tablist"`, `role="tabpanel"`)
}

// A parent in another project is refused through the forms, and the ticket
// keeps its fields.
func TestCrossProjectParentRefusedByForms(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Mine"})
	other, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	ticket(t, e, other, core.TicketInput{Title: "Theirs"})
	c := e.Client()
	for _, path := range []string{"/t/VAQ-1", "/p/VAQ/tickets"} {
		r := c.Post(path, url.Values{"title": {"Mine"}, "parent": {"OTH-1"}})
		if r.Status != 422 {
			t.Fatalf("%s: %d", path, r.Status)
		}
		contains(t, r.Body, "The parent must be in the same project.", `value="OTH-1"`)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM tickets WHERE parent_id IS NOT NULL`); n != 0 {
		t.Errorf("%d tickets got a parent", n)
	}
	if n := dbCount(t, e, `SELECT count(*) FROM tickets`); n != 2 {
		t.Errorf("%d tickets", n)
	}
}
