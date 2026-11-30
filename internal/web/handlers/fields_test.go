package handlers_test

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// fields posts form to key's field route the way htmx does, with the
// ticket's version now unless form names one.
func fields(t *testing.T, e *webtest.Env, c *webtest.Client, key string, form url.Values) *webtest.Response {
	t.Helper()
	if form.Get("version") == "" {
		k, _ := core.ParseTicketKey(key)
		tk, _, err := e.Deps.Core.ResolveTicket(bg, e.Deps.R, k)
		if err != nil {
			t.Fatal(err)
		}
		form.Set("version", strconv.FormatInt(tk.Version, 10))
	}
	return c.PostHX("/t/"+key+"/fields", form)
}

func ticketNow(t *testing.T, e *webtest.Env, id string) gen.Ticket {
	t.Helper()
	tk, err := e.Deps.R.GetTicket(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func tagNames(t *testing.T, e *webtest.Env, id string) []string {
	t.Helper()
	tags, err := e.Deps.R.ListTicketTags(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, g := range tags {
		out = append(out, g.Name)
	}
	return out
}

// barText is the field bar's text in a page or part.
func barText(t *testing.T, body string) string {
	t.Helper()
	i, j := strings.Index(body, "data-field-bar"), strings.Index(body, "data-field-bar-end")
	if i < 0 || j < i {
		t.Fatalf("no field bar in %s", body)
	}
	return text(body[i:j])
}

// TestFieldsPatchOne (VAQ-173, ruling V-R5): one field sent is the one
// field changed, in one ticket.updated event, and htmx gets the head back.
func TestFieldsPatchOne(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Keep me", Body: "And me.", Tags: []string{"ui"}})
	c := e.Client()
	before := eventCount(t, e)
	r := fields(t, e, c, "VAQ-1", url.Values{"priority": {"1"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, `id="ticket-head"`)
	lacks(t, r.Body, "<html", `id="ticket-talk"`)
	if !strings.Contains(barText(t, r.Body), "Urgent") {
		t.Errorf("the bar doesn't show the new priority: %s", barText(t, r.Body))
	}
	got := ticketNow(t, e, tk.ID)
	if got.Priority != 1 || got.Title != "Keep me" || got.Body != "And me." || got.StatusID != tk.StatusID || got.Version != 2 {
		t.Fatalf("%+v", got)
	}
	if n := eventCount(t, e) - before; n != 1 {
		t.Fatalf("%d events", n)
	}
	var payload string
	if err := e.Deps.DB.QueryRow(`SELECT payload FROM events WHERE kind = 'ticket.updated'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var pl struct{ Changes map[string]any }
	if err := json.Unmarshal([]byte(payload), &pl); err != nil {
		t.Fatal(err)
	}
	if len(pl.Changes) != 1 || pl.Changes["priority"] == nil {
		t.Fatalf("changes %v", pl.Changes)
	}
	if tags := tagNames(t, e, tk.ID); len(tags) != 1 || tags[0] != "ui" {
		t.Fatalf("tags %v", tags)
	}

	// Without htmx the route answers 303 to the ticket with a toast.
	r = c.Post("/t/VAQ-1/fields", url.Values{"priority": {"2"}, "version": {"2"}})
	if r.Status != 303 || r.Location != "/t/VAQ-1" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "Ticket saved.")

	// The title and the description: the description answers its own part.
	r = fields(t, e, c, "VAQ-1", url.Values{"title": {"A new title"}})
	contains(t, r.Body, `id="ticket-head"`, "A new title")
	r = fields(t, e, c, "VAQ-1", url.Values{"body": {"Now *this*."}})
	contains(t, r.Body, `id="ticket-desc"`, "<em>this</em>")
	// The head comes along out of band, at the new version.
	contains(t, r.Body, `id="ticket-head" data-version="5" data-saved-from="4" hx-swap-oob="true"`, `name="version" value="5"`)
	if got := ticketNow(t, e, tk.ID); got.Title != "A new title" || got.Body != "Now *this*." || got.Priority != 2 {
		t.Fatalf("%+v", got)
	}
	// A blank title is refused under the title box, nothing written.
	before = eventCount(t, e)
	r = fields(t, e, c, "VAQ-1", url.Values{"title": {" "}})
	if r.Status != 200 {
		t.Fatal(r.Status)
	}
	contains(t, r.Body, "Enter a title.", `aria-invalid="true"`)
	if eventCount(t, e) != before {
		t.Fatal("a refused title wrote an event")
	}
	// A refused description keeps what was typed in the open editor.
	r = fields(t, e, c, "VAQ-1", url.Values{"body": {"bad \x00 text"}})
	contains(t, r.Body, `id="ticket-desc"`, `aria-invalid="true"`, "bad")
}

// TestFieldsOwnSaveMarked: a head answered for the page's own save names
// the version it was saved from and the version now, so app.js can carry
// an open description editor forward (only when it was at that version);
// a stale answer and a live refresh name no save.
func TestFieldsOwnSaveMarked(t *testing.T) {
	e := webtest.New(t)
	tk := ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	c := e.Client()
	r := fields(t, e, c, "VAQ-1", url.Values{"priority": {"2"}, "version": {"1"}})
	contains(t, r.Body, `id="ticket-head" data-version="2" data-saved-from="1"`)
	contains(t, c.Get("/t/VAQ-1").Body, `id="ticket-head" data-version="2" hx-get=`)
	if _, err := e.Deps.Core.UpdateTicket(bg, e.Deps.Actor.ID, tk.ID, core.TicketInput{Title: "Theirs", StatusID: tk.StatusID}); err != nil {
		t.Fatal(err)
	}
	r = fields(t, e, c, "VAQ-1", url.Values{"priority": {"1"}, "version": {"2"}})
	contains(t, r.Body, `id="ticket-head" data-version="3" hx-get=`)
	lacks(t, r.Body, "data-saved-from")
}

// TestFieldsStale (Review focus 1): a chip saved from a page opened before
// someone else's change is refused with the toast, the head comes back
// with the current values, and nothing changes.
func TestFieldsStale(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Original"})
	if _, err := e.Deps.Core.UpdateTicket(bg, e.Deps.Actor.ID, tk.ID, core.TicketInput{Title: "Theirs", StatusID: tk.StatusID, Priority: 3}); err != nil {
		t.Fatal(err)
	}
	before := eventCount(t, e)
	r := fields(t, e, e.Client(), "VAQ-1", url.Values{"priority": {"1"}, "version": {"1"}})
	if r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	trig := r.Header.Get("HX-Trigger")
	if !strings.Contains(trig, "This ticket changed since you opened it.") || !strings.Contains(trig, "vq:toast") {
		t.Fatalf("HX-Trigger %q", trig)
	}
	contains(t, r.Body, `id="ticket-head"`, "Theirs", `name="version" value="2"`)
	if !strings.Contains(barText(t, r.Body), "Medium") {
		t.Errorf("the bar doesn't show the current priority: %s", barText(t, r.Body))
	}
	if got := ticketNow(t, e, tk.ID); got.Priority != 3 || got.Version != 2 {
		t.Fatalf("%+v", got)
	}
	if eventCount(t, e) != before {
		t.Fatal("a stale save wrote an event")
	}
	// Without htmx: back to the ticket with the same words.
	c := e.Client()
	r = c.Post("/t/VAQ-1/fields", url.Values{"priority": {"1"}, "version": {"1"}})
	if r.Status != 303 {
		t.Fatal(r.Status)
	}
	contains(t, c.Follow(r).Body, "This ticket changed since you opened it.")
}

// A stale description save keeps the draft, and says so above the box in
// a note that stays, not only in the toast (the review's minor 3).
func TestFieldsDescriptionStaleNote(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Original"})
	if _, err := e.Deps.Core.UpdateTicket(bg, e.Deps.Actor.ID, tk.ID, core.TicketInput{Title: "Theirs", StatusID: tk.StatusID, Body: "Their text."}); err != nil {
		t.Fatal(err)
	}
	r := fields(t, e, e.Client(), "VAQ-1", url.Values{"body": {"My draft."}, "version": {"1"}})
	desc := r.Body[strings.Index(r.Body, `id="ticket-desc"`):]
	i := strings.Index(desc, `role="alert"`)
	j := strings.Index(desc, "<textarea")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("no note above the box: %s", desc)
	}
	contains(t, desc[i:j], "This ticket changed since you opened it.")
	contains(t, desc, "My draft.", `name="version" value="2"`)
	if got := ticketNow(t, e, tk.ID); got.Body != "Their text." {
		t.Fatalf("%+v", got)
	}
	// A save that goes through has no note.
	r = fields(t, e, e.Client(), "VAQ-1", url.Values{"body": {"My draft."}, "version": {"2"}})
	lacks(t, r.Body, `role="alert"`)
}

// TestFieldsTags (Review focus 3): tags typed loosely.
func TestFieldsTags(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "One"})
	ticket(t, e, p, core.TicketInput{Title: "Two", Tags: []string{"ui"}})
	c := e.Client()
	// UI onto an existing ui keeps ui.
	fields(t, e, c, "VAQ-1", url.Values{"add_tag": {"UI"}})
	if got := tagNames(t, e, tk.ID); len(got) != 1 || got[0] != "ui" {
		t.Fatalf("%v", got)
	}
	// A comma-separated paste adds each.
	r := fields(t, e, c, "VAQ-1", url.Values{"add_tag": {"a, b"}})
	if got := tagNames(t, e, tk.ID); strings.Join(got, ",") != "a,b,ui" {
		t.Fatalf("%v", got)
	}
	contains(t, r.Body, `aria-label="Remove tag a"`, `aria-label="Remove tag ui"`)
	// A blank adds and removes nothing, and writes no event.
	before := eventCount(t, e)
	fields(t, e, c, "VAQ-1", url.Values{"add_tag": {" , "}})
	if eventCount(t, e) != before || len(tagNames(t, e, tk.ID)) != 3 {
		t.Fatal("a blank tag changed something")
	}
	// The whole set at once.
	fields(t, e, c, "VAQ-1", url.Values{"tags": {"b, UI"}})
	if got := tagNames(t, e, tk.ID); strings.Join(got, ",") != "b,ui" {
		t.Fatalf("%v", got)
	}
	// Removing the last tag leaves "+ Tags".
	fields(t, e, c, "VAQ-1", url.Values{"remove_tag": {"B"}})
	r = fields(t, e, c, "VAQ-1", url.Values{"remove_tag": {"ui"}})
	if got := tagNames(t, e, tk.ID); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	contains(t, barText(t, r.Body), "Tags + Tags")

	// The type-ahead offers the project's tags that match.
	ticket(t, e, p, core.TicketInput{Title: "Three", Tags: []string{"backend", "bug"}})
	r = c.GetHX("/t/VAQ-1/tag-targets?add_tag=b")
	contains(t, r.Body, `<option value="backend">`, `<option value="bug">`)
	lacks(t, r.Body, `value="ui"`)
	// After a comma it completes the last name.
	r = c.GetHX("/t/VAQ-1/tag-targets?add_tag=" + url.QueryEscape("ui, bu"))
	contains(t, r.Body, `<option value="ui, bug">`)
}

// TestFieldsParent: the parent typed as a key.
func TestFieldsParent(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	one := ticket(t, e, p, core.TicketInput{Title: "One"})
	ticket(t, e, p, core.TicketInput{Title: "Two", ParentID: one.ID})
	oth, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	mover := ticket(t, e, oth, core.TicketInput{Title: "Mover"})
	ticket(t, e, oth, core.TicketInput{Title: "Stays"})
	if _, err := e.Deps.Core.MoveTicketToProject(bg, e.Deps.Actor.ID, mover.ID, p.ID, 0); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	before := eventCount(t, e)
	for parent, msg := range map[string]string{
		"OTH-2":   "The parent must be in the same project.",
		"VAQ-2":   "That ticket is a sub-ticket of this one.",
		"VAQ-50":  "No ticket VAQ-50.",
		"garbage": "That isn&#39;t a ticket key.",
	} {
		r := fields(t, e, c, "VAQ-1", url.Values{"parent": {parent}})
		if r.Status != 200 {
			t.Fatalf("%s: %d", parent, r.Status)
		}
		contains(t, r.Body, msg, `aria-invalid="true"`, `value="`+parent+`"`)
	}
	if eventCount(t, e) != before {
		t.Fatal("a refused parent wrote an event")
	}
	// An old key resolves to the key now.
	r := fields(t, e, c, "VAQ-1", url.Values{"parent": {"oth-1"}})
	contains(t, barText(t, r.Body), "Parent VAQ-3")
	// A bare number is this project's.
	fields(t, e, c, "VAQ-2", url.Values{"parent": {"3"}})
	if got := ticketNow(t, e, tkID(t, e, p, 2)); got.ParentID.String != mover.ID {
		t.Fatalf("parent %q", got.ParentID.String)
	}
	// "" clears it.
	r = fields(t, e, c, "VAQ-1", url.Values{"parent": {""}})
	if got := ticketNow(t, e, one.ID); got.ParentID.Valid {
		t.Fatal("parent kept")
	}
	contains(t, barText(t, r.Body), "Parent + Parent")

	// The type-ahead offers this project's tickets only.
	r = c.GetHX("/t/VAQ-1/parent-targets?parent=" + url.QueryEscape("Sta"))
	lacks(t, r.Body, "OTH-2")
	r = c.GetHX("/t/VAQ-1/parent-targets?parent=Mov")
	contains(t, r.Body, `value="VAQ-3"`)
	lacks(t, r.Body, `value="VAQ-1"`)
}

func tkID(t *testing.T, e *webtest.Env, p gen.Project, n int64) string {
	t.Helper()
	tk, err := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: p.ID, Number: n})
	if err != nil {
		t.Fatal(err)
	}
	return tk.ID
}

// TestFieldsWorkflowOff: with the workflow off the tier and model are
// ignored, and the bar has no Tier.
func TestFieldsWorkflowOff(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Work", Tier: "heavy", Model: "m-1"})
	c := e.Client()
	before := eventCount(t, e)
	r := fields(t, e, c, "VAQ-1", url.Values{"tier": {"light"}, "model": {"m-2"}})
	if got := ticketNow(t, e, tk.ID); got.Tier != "heavy" || got.Model != "m-1" || eventCount(t, e) != before {
		t.Fatalf("%q %q", got.Tier, got.Model)
	}
	lacks(t, r.Body, "data-tier", `data-field="tier"`)

	// With it on, the tier menu saves, and so does the model.
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	r = fields(t, e, c, "VAQ-1", url.Values{"tier": {"light"}})
	contains(t, r.Body, `data-field="tier"`)
	r = fields(t, e, c, "VAQ-1", url.Values{"model": {"m-2"}})
	contains(t, r.Body, "m-2")
	if got := ticketNow(t, e, tk.ID); got.Tier != "light" || got.Model != "m-2" {
		t.Fatalf("%q %q", got.Tier, got.Model)
	}
	r = fields(t, e, c, "VAQ-1", url.Values{"tier": {"huge"}})
	contains(t, r.Body, "Choose design, light, standard or heavy.")
}

// TestFieldsClaimNotice (ruling V-R12): a chip saved on a ticket someone
// else claims goes through and says so; the Assignee chip shows the claim.
func TestFieldsClaimNotice(t *testing.T) {
	e, c, _ := warnEnv(t)
	contains(t, barText(t, c.Get("/t/VAQ-1").Body), "bot · until 12:15 UTC")
	r := fields(t, e, c, "VAQ-1", url.Values{"title": {"Saved"}})
	if r.Status != 200 {
		t.Fatal(r.Status)
	}
	if trig := r.Header.Get("HX-Trigger"); !strings.Contains(trig, botWarning) || strings.Contains(trig, `"error"`) {
		t.Fatalf("HX-Trigger %q", trig)
	}
	contains(t, r.Body, "Saved")
	// Without htmx the toast says the same.
	r = c.Post("/t/VAQ-1/fields", url.Values{"priority": {"2"}})
	contains(t, c.Follow(r).Body, botWarning)
	// The owner's own save on an unclaimed ticket says nothing more.
	e2, _ := agentEnv(t)
	if trig := fields(t, e2, e2.Client(), "VAQ-1", url.Values{"title": {"x"}}).Header.Get("HX-Trigger"); trig != "" {
		t.Fatalf("HX-Trigger %q", trig)
	}
}

// TestEditPageRedirects (ruling V-R5): the edit page is gone.
func TestEditPageRedirects(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	for in, want := range map[string]string{"/t/VAQ-1/edit": "/t/VAQ-1", "/t/vaq-01/edit": "/t/VAQ-1"} {
		if r := e.Client().Get(in); r.Status != 301 || r.Location != want {
			t.Errorf("%s: %d %q", in, r.Status, r.Location)
		}
	}
}

// TestTicketPostGone: the full form's POST is gone.
func TestTicketPostGone(t *testing.T) {
	e := webtest.New(t)
	tk := ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	if r := e.Client().Post("/t/VAQ-1", url.Values{"title": {"y"}}); r.Status != 405 {
		t.Fatalf("%d", r.Status)
	}
	if got := ticketNow(t, e, tk.ID); got.Title != "x" {
		t.Fatal(got.Title)
	}
}

// TestCommentEditInPlace: Edit reads the form into the comment, Save
// answers the comment, and Cancel reads the comment back.
func TestCommentEditInPlace(t *testing.T) {
	e := webtest.New(t)
	tk := ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	cm, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, tk.ID, "First *thoughts*.")
	if err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	page := c.Get("/t/VAQ-1").Body
	contains(t, page, `hx-get="/t/VAQ-1/comments/`+cm.ID+`/edit"`)
	r := c.GetHX("/t/VAQ-1/comments/" + cm.ID + "/edit")
	if r.Status != 200 {
		t.Fatal(r.Status)
	}
	contains(t, r.Body, `id="c-`+cm.ID+`"`, "First *thoughts*.</textarea>", `hx-post="/t/VAQ-1/comments/`+cm.ID+`"`, `hx-select="#c-`+cm.ID+`"`)
	lacks(t, r.Body, "<html")
	r = c.PostHX("/t/VAQ-1/comments/"+cm.ID, url.Values{"body": {"Second thoughts."}})
	if r.Status != 200 {
		t.Fatal(r.Status)
	}
	contains(t, r.Body, `id="c-`+cm.ID+`"`, "Second thoughts.")
	lacks(t, r.Body, "<textarea", "<html")
	// A refused edit answers the form again with its message.
	r = c.PostHX("/t/VAQ-1/comments/"+cm.ID, url.Values{"body": {" "}})
	contains(t, r.Body, "Write a comment.", "<textarea")
	// Without JavaScript the ?edit= path stays.
	contains(t, c.Get("/t/VAQ-1?edit="+cm.ID).Body, "Second thoughts.</textarea>")
	// Someone else's comment has no edit form.
	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "builder")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := e.Deps.Core.AddComment(bg, agent.ID, tk.ID, "Theirs.")
	if err != nil {
		t.Fatal(err)
	}
	if r := c.GetHX("/t/VAQ-1/comments/" + theirs.ID + "/edit"); strings.Contains(r.Body, "<textarea") {
		t.Fatal("an edit form for someone else's comment")
	}
}

// TestLinkRemoveAsks: Remove on a link asks first.
func TestLinkRemoveAsks(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	a := ticket(t, e, p, core.TicketInput{Title: "One"})
	ticket(t, e, p, core.TicketInput{Title: "Two"})
	if _, err := e.Deps.Core.AddLink(bg, e.Deps.Actor.ID, a.ID, "blocks", core.TicketKey{Project: "VAQ", Number: 2}); err != nil {
		t.Fatal(err)
	}
	contains(t, e.Client().Get("/t/VAQ-1").Body, `data-confirm="Remove this link?"`)
}

// TestFieldBarMenus: each menu chip offers its choices as buttons, the
// current one marked, and the bar keeps its order.
func TestFieldBarMenus(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ss := statuses(t, e, p)
	ticket(t, e, p, core.TicketInput{Title: "x", StatusID: ss[1].ID})
	page := e.Client().Get("/t/VAQ-1").Body
	contains(t, page,
		`<details data-menu="field-status" data-field="status"`,
		`<details data-menu="field-priority" data-field="priority"`,
		`<details data-menu="field-assignee" data-field="assignee"`,
		`<details data-menu="field-milestone" data-field="milestone"`,
		`action="/t/VAQ-1/fields"`, `hx-post="/t/VAQ-1/fields"`,
		`name="status" value="`+ss[1].ID+`" aria-current="true"`,
		`list="parent-targets"`, `list="tag-targets"`, `hx-get="/t/VAQ-1/tag-targets"`,
	)
	lacks(t, page, "Edit ticket", `href="/t/VAQ-1/edit"`)
}

// TestFieldBarListLinks: each set field's menu ends with a link to the list
// filtered to its value, a tag's name links the list too, an unset field has
// none, and Parent keeps "Open VAQ-1" (AA-R8).
func TestFieldBarListLinks(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Beta"})
	if err != nil {
		t.Fatal(err)
	}
	parent := ticket(t, e, p, core.TicketInput{Title: "Parent"})
	tk := ticket(t, e, p, core.TicketInput{Title: "Child", ParentID: parent.ID, MilestoneID: m.ID, AssigneeID: e.Deps.Actor.ID, Tags: []string{"ui"}})
	_ = tk
	bare := ticket(t, e, p, core.TicketInput{Title: "Bare"})
	_ = bare
	c := e.Client()
	body := c.Get("/t/VAQ-2").Body
	st := statusID(t, e, "Todo")
	contains(t, body,
		`href="/p/VAQ/list?status=`+st+`"`, "All in Todo →",
		`href="/p/VAQ/list?assignee=`+e.Deps.Actor.ID+`"`, "All assigned to ",
		`href="/p/VAQ/list?milestone=`+m.ID+`"`, "All in Beta →",
		`href="/p/VAQ/list?tag=ui"`, `title="All tagged ui"`, `aria-label="Remove tag ui"`,
		"Open VAQ-1", "data-menu-list")
	// Priority and tier get no list link.
	if n := strings.Count(body, "data-menu-list"); n != 3 {
		t.Fatalf("%d list links, want 3 (status, assignee, milestone)", n)
	}
	// A ticket with none of them offers only the status link.
	bareBody := c.Get("/t/VAQ-3").Body
	if n := strings.Count(bareBody, "data-menu-list"); n != 1 {
		t.Fatalf("bare ticket: %d list links", n)
	}
	lacks(t, bareBody, "All assigned to", "All in Beta")
	// The part a chip save answers carries them too.
	r := fields(t, e, c, "VAQ-3", url.Values{"tags": {"api"}})
	contains(t, r.Body, `href="/p/VAQ/list?tag=api"`)
}

// TestDescriptionClickTarget (AD-R14): the rendered description is the
// click target (data-click-edit) beside an Edit control
// (data-edit-control); an empty one says "Add a description", linking the
// editor's address; one's own comment's text is a click target and its
// Edit the control, someone else's comment neither.
func TestDescriptionClickTarget(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Has text", Body: "Some *text*."})
	empty := ticket(t, e, p, core.TicketInput{Title: "Empty"})
	c := e.Client()
	page := c.Get("/t/VAQ-1").Body
	desc := page[strings.Index(page, `id="ticket-desc"`):]
	desc = desc[:strings.Index(desc, "</em>")]
	contains(t, desc, `data-click-edit="ticket-desc"`, `data-edit-control`, `href="/t/VAQ-1?edit=description#description"`)
	lacks(t, page, "No description.", "Add a description")

	page = c.Get("/t/VAQ-2").Body
	desc = page[strings.Index(page, `id="ticket-desc"`):]
	desc = desc[:strings.Index(desc, "</div>")]
	contains(t, desc, "Add a description", `href="/t/VAQ-2?edit=description#description"`, `hx-get="/t/VAQ-2?edit=description"`, `data-edit-control`, `data-desc-edit`)
	lacks(t, desc, `data-click-edit`, "No description.")

	mine, err := e.Deps.Core.AddComment(bg, e.Deps.Actor.ID, empty.ID, "Mine.")
	if err != nil {
		t.Fatal(err)
	}
	agent, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "builder")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := e.Deps.Core.AddComment(bg, agent.ID, empty.ID, "Theirs.")
	if err != nil {
		t.Fatal(err)
	}
	page = c.Get("/t/VAQ-2").Body
	li := func(id string) string {
		s := page[strings.Index(page, `id="c-`+id+`"`):]
		return s[:strings.Index(s, "</li>")]
	}
	contains(t, li(mine.ID), `data-click-edit="c-`+mine.ID+`"`, `data-edit-control`)
	lacks(t, li(theirs.ID), `data-click-edit`, `data-edit-control`)
}

// TestDescriptionConflictShowsCurrent (AD-R14): a stale description save
// answers the editor with what was typed, the note, and a folded "Current
// description" holding the description as it is now, rendered and linked.
func TestDescriptionConflictShowsCurrent(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Original"})
	ticket(t, e, p, core.TicketInput{Title: "Second"})
	if _, err := e.Deps.Core.UpdateTicket(bg, e.Deps.Actor.ID, tk.ID, core.TicketInput{Title: "Original", StatusID: tk.StatusID, Body: "Their **text**, see VAQ-2."}); err != nil {
		t.Fatal(err)
	}
	r := fields(t, e, e.Client(), "VAQ-1", url.Values{"body": {"My draft."}, "version": {"1"}})
	desc := r.Body[strings.Index(r.Body, `id="ticket-desc"`):]
	desc = desc[:strings.Index(desc, `id="ticket-head"`)]
	contains(t, desc, "This ticket changed since you opened it.", "My draft.</textarea>")
	i := strings.Index(desc, "<details data-desc-current")
	if i < 0 {
		t.Fatalf("no folded current description: %s", desc)
	}
	fold := desc[i:]
	fold = fold[:strings.Index(fold, "</details>")]
	contains(t, fold, "Current description</summary>", "Their <strong>text</strong>", `<a href="/t/VAQ-2" title="VAQ-2 · Second" rel="nofollow">VAQ-2</a>`)
	// A save that goes through, and an editor opened afresh, fold nothing.
	r = fields(t, e, e.Client(), "VAQ-1", url.Values{"body": {"My draft."}, "version": {"2"}})
	lacks(t, r.Body, "data-desc-current")
	lacks(t, e.Client().Get("/t/VAQ-1?edit=description").Body, "data-desc-current")
}
