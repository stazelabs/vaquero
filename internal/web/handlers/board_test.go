package handlers_test

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

func statusID(t *testing.T, e *webtest.Env, name string) string {
	t.Helper()
	for _, s := range statuses(t, e, mustProject(t, e)) {
		if s.Name == name {
			return s.ID
		}
	}
	t.Fatalf("no status %s", name)
	return ""
}

func TestBoardShowsActiveColumnsAndRails(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	page := e.Client().Get("/p/VAQ/board").Body
	contains(t, page, `id="board"`, "<details", "Backlog", "Cancelled", "Todo", "In progress", "In review", "Done",
		`href="/p/VAQ/list"`, `href="/p/VAQ/settings"`, `href="/p/VAQ/new"`)
	if n := strings.Count(page, "data-board-column"); n != 6 {
		t.Fatalf("%d columns", n)
	}
}

func TestReadyCardMarked(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "ready"})
	ticket(t, e, p, core.TicketInput{Title: "taken", AssigneeID: e.Deps.Actor.ID})
	page := e.Client().Get("/p/VAQ/board").Body
	if n := strings.Count(page, "data-ready"); n != 1 {
		t.Fatalf("%d ready cards", n)
	}
	contains(t, page, `data-card="VAQ-1" data-ready`)
}

func TestFilterChipsInURL(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "tagged", Tags: []string{"ui"}})
	ticket(t, e, p, core.TicketInput{Title: "plain"})
	c := e.Client()
	all := c.Get("/p/VAQ/board").Body
	contains(t, all, `href="/p/VAQ/board?tag=ui"`, `href="/p/VAQ/board?mine=1"`, `href="/p/VAQ/board?agents=1"`, `href="/p/VAQ/board?priority=1"`)
	page := c.Get("/p/VAQ/board?tag=ui").Body
	contains(t, page, `data-card="VAQ-1"`, `aria-current="true"`, "Clear filters")
	lacks(t, page, `data-card="VAQ-2"`)
	// The fragment keeps the filter for live refreshes and drops.
	contains(t, page, `data-filter="tag=ui"`)
	// Odd filter input renders, empty.
	for _, q := range []string{"priority=9", "tag=no-such-tag", "milestone=garbage", "tag=" + strings.Repeat("x", 500)} {
		if r := c.Get("/p/VAQ/board?" + q); r.Status != 200 {
			t.Errorf("%s: %d", q, r.Status)
		}
	}
}

// The Milestone menu's items carry each milestone's due day, "2 of 3
// done" and a bar, "No milestone · N open" last; chosen, its button names
// it and a strip above the columns does too, with a clear that keeps the
// other filters (VAQ-372). The board has no milestone panel.
func TestMilestoneMenuAndStrip(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Beta", DueOn: "2026-12-15"})
	if err != nil {
		t.Fatal(err)
	}
	done := statusID(t, e, "Done")
	ticket(t, e, p, core.TicketInput{Title: "a", MilestoneID: m.ID, StatusID: done, Tags: []string{"ui"}})
	ticket(t, e, p, core.TicketInput{Title: "b", MilestoneID: m.ID, StatusID: done})
	ticket(t, e, p, core.TicketInput{Title: "c", MilestoneID: m.ID})
	ticket(t, e, p, core.TicketInput{Title: "loose"})
	c := e.Client()
	page := c.Get("/p/VAQ/board").Body
	menu := between(t, page, `<details data-menu="milestone"`, "</details>")
	lacks(t, between(t, page, `<details data-menu="milestone"`, "</summary>"), "Milestone:")
	contains(t, menu, `<li data-menu-item="Beta">`, "Dec 15, 2026 · 2 of 3 done", `<progress value="2" max="3"`,
		`href="/p/VAQ/board?milestone=`+m.ID+`"`, `<li data-menu-item="No milestone · 1 open">`, `href="/p/VAQ/board?milestone=none"`)
	if strings.Index(menu, "Beta") > strings.Index(menu, "No milestone") {
		t.Error("No milestone isn't last")
	}
	lacks(t, page, `aria-label="Milestones"`, "data-milestones", "data-milestone-strip")

	page = c.Get("/p/VAQ/board?tag=ui&milestone=" + m.ID).Body
	contains(t, between(t, page, `<details data-menu="milestone"`, "</summary>"), "Milestone: Beta")
	strip := between(t, page, "<div data-milestone-strip", "</div>")
	contains(t, strip, `<span class="font-medium text-ink">Beta</span>`, "· Dec 15, 2026", "· 2 of 3 done", `<progress value="2" max="3"`,
		`href="/p/VAQ/board?tag=ui" aria-label="Clear the milestone filter"`)
	page = c.Get("/p/VAQ/board?milestone=none").Body
	contains(t, between(t, page, `<details data-menu="milestone"`, "</summary>"), "Milestone: No milestone")
	contains(t, between(t, page, "<div data-milestone-strip", "</div>"), "No milestone</span> · 1 open", `href="/p/VAQ/board" aria-label="Clear the milestone filter"`)

	// The list shares the menu, without the board's count.
	list := c.Get("/p/VAQ/list?milestone=" + m.ID).Body
	menu = between(t, list, `<details data-menu="milestone"`, "</details>")
	contains(t, menu, "Milestone: Beta", "Dec 15, 2026 · 2 of 3 done", `<li data-menu-item="No milestone">`)
	lacks(t, list, "data-milestone-strip")
}

// between is the part of s from the first start to the next end after it.
func between(t *testing.T, s, start, end string) string {
	t.Helper()
	i := strings.Index(s, start)
	if i < 0 {
		t.Fatalf("no %s", start)
	}
	j := strings.Index(s[i:], end)
	if j < 0 {
		t.Fatalf("no %s after %s", end, start)
	}
	return s[i : i+j]
}

func TestMoveEndpoint(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "one"})
	ticket(t, e, p, core.TicketInput{Title: "two"})
	ip := statusID(t, e, "In progress")
	c := e.Client()
	r := c.PostHX("/t/VAQ-1/move", url.Values{"status": {ip}, "before": {""}, "after": {""}, "filter": {""}})
	if r.Status != 200 || !strings.HasPrefix(strings.TrimSpace(r.Body), `<div id="board"`) {
		t.Fatalf("%d %.80q", r.Status, r.Body)
	}
	if tk, _, _ := e.Deps.Core.ResolveTicket(bg, e.Deps.R, core.TicketKey{Project: "VAQ", Number: 1}); tk.StatusID != ip {
		t.Fatal("not moved")
	}
	// Reorder by key: two above one.
	r = c.PostHX("/t/VAQ-2/move", url.Values{"status": {ip}, "before": {""}, "after": {"vaq-1"}})
	if i, j := strings.Index(r.Body, `data-card="VAQ-2"`), strings.Index(r.Body, `data-card="VAQ-1"`); i < 0 || i > j {
		t.Fatalf("order: %d %d", i, j)
	}
	// Without htmx: back to the board.
	r = c.Post("/t/VAQ-1/move", url.Values{"status": {statusID(t, e, "Todo")}})
	if r.Status != 303 || r.Location != "/p/VAQ/board" {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
}

// Review Focus 2: a drop from a stale page.
func TestMoveToDeletedStatus(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "one"})
	c := e.Client()
	r := c.PostHX("/t/VAQ-1/move", url.Values{"status": {"gone"}})
	if r.Status != 200 || r.Header.Get("HX-Refresh") != "true" {
		t.Fatalf("%d %v", r.Status, r.Header)
	}
	contains(t, c.Get("/p/VAQ").Body, "Choose a status from this project.")
}

func TestMoveUnknownTicket(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	for _, key := range []string{"VAQ-99", "nonsense"} {
		r := c.PostHX("/t/"+key+"/move", url.Values{"status": {statusID(t, e, "Todo")}})
		if r.Status != 200 || r.Header.Get("HX-Refresh") != "true" {
			t.Fatalf("%s: %d", key, r.Status)
		}
	}
	contains(t, c.Get("/").Body, "That isn&#39;t a ticket key.")
}

func TestListViewShowsEverything(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "in backlog", StatusID: statusID(t, e, "Backlog")})
	ticket(t, e, p, core.TicketInput{Title: "cancelled one", StatusID: statusID(t, e, "Cancelled")})
	now := e.Deps.Core.Now
	e.Deps.Core.Now = func() time.Time { return webtest.Start.Add(-10 * 24 * time.Hour) }
	ticket(t, e, p, core.TicketInput{Title: "long done", StatusID: statusID(t, e, "Done")})
	e.Deps.Core.Now = now
	c := e.Client()
	boardPage := c.Get("/p/VAQ/board").Body
	contains(t, boardPage, "See older in the list", `href="/p/VAQ/list#status-`+statusID(t, e, "Done")+`"`)
	lacks(t, boardPage, "long done")
	list := c.Get("/p/VAQ/list").Body
	contains(t, list, "in backlog", "cancelled one", "long done", `href="/p/VAQ"`)
	contains(t, c.Get("/p/VAQ/list?priority=1").Body, "No tickets match.")
	// A tag no ticket carries says so instead (VAQ-134).
	contains(t, c.Get("/p/VAQ/list?tag=nothing").Body, "No tag nothing in this project.")
}

// "See older in the list" leads to the list's done section, keeping the
// board's filter (VAQ-367), and the list has a chip per status category
// (VAQ-39).
func TestOlderLinksToDoneList(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "in backlog", StatusID: statusID(t, e, "Backlog")})
	now := e.Deps.Core.Now
	e.Deps.Core.Now = func() time.Time { return webtest.Start.Add(-10 * 24 * time.Hour) }
	ticket(t, e, p, core.TicketInput{Title: "long done", StatusID: statusID(t, e, "Done"), Tags: []string{"ui"}})
	e.Deps.Core.Now = now
	c := e.Client()
	contains(t, c.Get("/p/VAQ/board?tag=ui").Body, "See older in the list", `href="/p/VAQ/list?tag=ui#status-`+statusID(t, e, "Done")+`"`)
	list := c.Get("/p/VAQ/list?category=done").Body
	contains(t, list, "long done", `href="/p/VAQ/list"`, "Clear filters")
	lacks(t, list, "in backlog")
	all := c.Get("/p/VAQ/list").Body
	contains(t, all, `href="/p/VAQ/list?category=done"`, `href="/p/VAQ/list?category=backlog"`, "In review")
	lacks(t, c.Get("/p/VAQ/board").Body, `href="/p/VAQ/board?category=done"`)
	// The web filter reads an unknown category as any.
	contains(t, c.Get("/p/VAQ/list?category=nope").Body, "long done", "in backlog")
	// The board ignores category: every column stays, nothing to clear.
	board := c.Get("/p/VAQ/board?category=done").Body
	contains(t, board, "in backlog", `data-filter=""`)
	lacks(t, board, "Clear filters", "category=done&amp;")
}

func TestBoardFragmentRoute(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	r := e.Client().Get("/p/VAQ/board/fragment?mine=1")
	if r.Status != 200 || !strings.HasPrefix(strings.TrimSpace(r.Body), `<div id="board"`) || strings.Contains(r.Body, "<html") {
		t.Fatalf("%d %.80q", r.Status, r.Body)
	}
	contains(t, r.Body, `data-filter="mine=1"`)
}

// Chips and menu items are links, so the one that is on says
// aria-current, inside a labelled group; a tag filter spelled in another
// case still marks its menu item and names the stored tag (VAQ-43).
func TestFilterChipsAccessible(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "tagged", Tags: []string{"école"}})
	for _, path := range []string{"/p/VAQ?tag=%C3%89cole", "/p/VAQ/board?tag=%C3%89cole", "/p/VAQ/list?tag=%C3%89cole"} {
		page := e.Client().Get(path).Body
		contains(t, page, `role="group" aria-label="Filters"`, `aria-current="true" class="block rounded`, ">école</a>",
			`aria-label="Remove filter Tag: école"`)
		lacks(t, page, "aria-pressed", ">École</a>")
	}
}

// A drop from a stale page names neighbours that are gone, in another
// project, or in another column: they are ignored and the card goes to the
// end of the column.
func TestMoveWithStaleNeighbourKeys(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "one"})
	ticket(t, e, p, core.TicketInput{Title: "two"})
	other, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	ticket(t, e, other, core.TicketInput{Title: "theirs"})
	ip := statusID(t, e, "In progress")
	c := e.Client()
	for _, nb := range []string{"VAQ-99", "garbage", "OTH-1", "VAQ-2"} { // gone, unparsable, other project, other column
		c.PostHX("/t/VAQ-1/move", url.Values{"status": {statusID(t, e, "Todo")}})
		r := c.PostHX("/t/VAQ-1/move", url.Values{"status": {ip}, "before": {nb}, "after": {nb}})
		if r.Status != 200 || r.Header.Get("HX-Refresh") != "" || !strings.HasPrefix(strings.TrimSpace(r.Body), `<div id="board"`) {
			t.Fatalf("%s: %d %v", nb, r.Status, r.Header)
		}
		if tk, _, _ := e.Deps.Core.ResolveTicket(bg, e.Deps.R, core.TicketKey{Project: "VAQ", Number: 1}); tk.StatusID != ip {
			t.Fatalf("%s: not moved", nb)
		}
	}
}

// TestListStatusFilter: ?status= keeps one status's group, opened, with a
// removable "Status: name" chip; another project's id matches nothing (AA-R8).
func TestListStatusFilter(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "under review", StatusID: statusID(t, e, "In review")})
	ticket(t, e, p, core.TicketInput{Title: "plain todo"})
	ticket(t, e, p, core.TicketInput{Title: "finished", StatusID: statusID(t, e, "Done")})
	c := e.Client()
	id := statusID(t, e, "In review")
	body := c.Get("/p/VAQ/list?status=" + id).Body
	contains(t, body, "under review", "Status: In review", `href="/p/VAQ/list"`)
	lacks(t, body, "plain todo", "finished")
	// A done group named by status opens, as with a category.
	done := c.Get("/p/VAQ/list?status=" + statusID(t, e, "Done")).Body
	contains(t, done, "finished", "Status: Done")
	if !strings.Contains(done, "data-list-group") || strings.Contains(done, "plain todo") {
		t.Fatal("wrong groups")
	}
	// Focus and the board ignore it.
	contains(t, c.Get("/p/VAQ/board?status="+id).Body, "plain todo")
	lacks(t, c.Get("/p/VAQ/board?status="+id).Body, "Status: In review")
	contains(t, c.Get("/p/VAQ/?status="+id).Body, "plain todo")
	// An id that isn't the project's matches nothing.
	other := c.Get("/p/VAQ/list?status=01JNOTAPROJECTSTATUS000000").Body
	lacks(t, other, "under review", "plain todo", "finished")
}
