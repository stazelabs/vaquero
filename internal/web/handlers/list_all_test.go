package handlers_test

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// allProjects makes VAQ (three tickets, one tagged "x", one in a
// milestone), OTH (one in progress) and an archived ARC (one ticket).
type allEnv struct {
	e             *webtest.Env
	vaq, oth, arc gen.Project
	milestoneID   string
}

func newAllEnv(t *testing.T) allEnv {
	t.Helper()
	e := webtest.New(t)
	mk := func(key string) gen.Project {
		p, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: key, Name: key + " project"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := allEnv{e: e, vaq: mk("VAQ"), oth: mk("OTH"), arc: mk("ARC")}
	m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, a.vaq.ID, core.MilestoneInput{Name: "Seat"})
	if err != nil {
		t.Fatal(err)
	}
	a.milestoneID = m.ID
	ticket(t, e, a.vaq, core.TicketInput{Title: "alpha one"})
	ticket(t, e, a.vaq, core.TicketInput{Title: "alpha two", Tags: []string{"x"}, MilestoneID: m.ID})
	ticket(t, e, a.vaq, core.TicketInput{Title: "alpha three", Tags: []string{"x"}})
	ticket(t, e, a.oth, core.TicketInput{Title: "other one", Tags: []string{"x"}, StatusID: statusIn(t, e, a.oth, "In progress")})
	ticket(t, e, a.arc, core.TicketInput{Title: "archived one"})
	if err := e.Deps.Core.SetProjectArchived(bg, e.Deps.Actor.ID, a.arc.ID, true); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAllList(t *testing.T) {
	a := newAllEnv(t)
	c := a.e.Client()
	// Every project not archived, rows in full.
	body := c.Get("/list").Body
	contains(t, body, "Tickets", `data-card="VAQ-1"`, `data-card="VAQ-3"`, `data-card="OTH-1"`, ">VAQ-3<", ">OTH-1<")
	lacks(t, body, `data-card="ARC-1"`, "Show changes")
	// An archived project named by id is included.
	q := url.Values{"project": {a.arc.ID, a.vaq.ID}}
	named := c.Get("/list?" + q.Encode()).Body
	contains(t, named, `data-card="ARC-1"`, `data-card="VAQ-1"`)
	lacks(t, named, `data-card="OTH-1"`)
	// An unknown id alone shows none.
	none := c.Get("/list?project=nope")
	if none.Status != 200 {
		t.Fatalf("status %d", none.Status)
	}
	contains(t, none.Body, "No tickets match.")
	lacks(t, none.Body, `data-card=`)
	// One project is its own page, keeping the rest of the filter.
	one := c.Get("/list?project=" + a.vaq.ID + "&tag=x&by=priority")
	if one.Status != 302 || one.Location != "/p/VAQ/list?by=priority&tag=x" {
		t.Fatalf("%d %q", one.Status, one.Location)
	}
	// By status groups by category, across projects.
	by := c.Get("/list?by=status&sort=status").Body
	contains(t, by, `data-list-group="category:todo"`, `data-list-group="category:in_progress"`)
	if strings.Index(by, "category:todo") > strings.Index(by, "category:in_progress") {
		t.Error("categories out of order")
	}
	// A status and a milestone filter are dropped; none is kept.
	dropped := c.Get("/list?status=" + statusIn(t, a.e, a.vaq, "Todo") + "&milestone=" + a.milestoneID).Body
	contains(t, dropped, `data-card="OTH-1"`, `data-card="VAQ-1"`)
	kept := c.Get("/list?milestone=none").Body
	contains(t, kept, `data-card="VAQ-1"`, `data-card="OTH-1"`)
	lacks(t, kept, `data-card="VAQ-2"`)
	// By milestone labels a group with its project.
	contains(t, c.Get("/list?by=milestone").Body, "VAQ · Seat")
	// No Milestone menu, a Projects menu.
	contains(t, body, "Projects: All")
	lacks(t, body, `data-menu="milestone"`, "data-project=")
}

// AB-R18 across projects: sort by status is the category, then the board
// order (project key first), since statuses differ between projects.
func TestAllListSortStatus(t *testing.T) {
	a := newAllEnv(t)
	body := a.e.Client().Get("/list?sort=status&by=priority").Body
	pos := func(k string) int { return strings.Index(body, `data-card="`+k+`"`) }
	// In progress (OTH-1) sorts after every todo of VAQ, though OTH < VAQ by key.
	if pos("OTH-1") < pos("VAQ-3") {
		t.Errorf("OTH-1 (in progress) before VAQ-3 (todo)")
	}
}

func TestProjectsMenu(t *testing.T) {
	a := newAllEnv(t)
	body := a.e.Client().Get("/p/VAQ/list?tag=x&milestone=" + a.milestoneID).Body
	contains(t, body, "Projects: VAQ", "All projects")
	ids := []string{a.oth.ID, a.vaq.ID}
	slices.Sort(ids)
	all := `href="/list?tag=x"`
	two := `href="/list?project=` + ids[0] + `&amp;project=` + ids[1] + `&amp;tag=x"`
	contains(t, body, all, two)
	// From /list a project toggles out: the link leaves one.
	span := a.e.Client().Get("/list?project=" + a.vaq.ID + "&project=" + a.oth.ID).Body
	contains(t, span, "Projects: OTH, VAQ")
}

// TestAllListPaging: a spanning list's and a view's closed groups are
// paged by their ids across projects (done), as a project's list is.
func TestAllListPaging(t *testing.T) {
	a := newAllEnv(t)
	e := a.e
	for _, p := range []gen.Project{a.vaq, a.oth} {
		done := statusIn(t, e, p, "Done")
		for range 30 {
			ticket(t, e, p, core.TicketInput{Title: "finished", StatusID: done})
		}
	}
	v, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: "Both", Query: "project=" + a.oth.ID + "&project=" + a.vaq.ID})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	rows := func(body string) int {
		return strings.Count(body, `data-card="VAQ-`) + strings.Count(body, `data-card="OTH-`)
	}
	for _, base := range []string{"/list", "/views/" + v.ID} {
		body := c.Get(base).Body
		contains(t, body, `data-list-group="done"`, "group=done")
		if n := rows(body); n != 4+50 {
			t.Fatalf("%s: %d rows, want 4 open and 50 finished", base, n)
		}
		page := c.Get(base + "?" + url.Values{"project": {a.oth.ID, a.vaq.ID}, "group": {"done"}, "offset": {"50"}}.Encode()).Body
		if n := rows(page); n != 10 || strings.Contains(page, "<html") {
			t.Fatalf("%s page: %d rows", base, n)
		}
		all := c.Get(base + "?" + url.Values{"project": {a.oth.ID, a.vaq.ID}, "shown": {"done:100"}}.Encode()).Body
		if n := rows(all); n != 64 {
			t.Fatalf("%s shown=done:100: %d rows", base, n)
		}
		for _, bad := range []string{"500", "-1"} {
			r := c.Get(base + "?" + url.Values{"project": {a.oth.ID, a.vaq.ID}, "group": {"done"}, "offset": {bad}}.Encode())
			if r.Status != 200 || strings.TrimSpace(r.Body) != "" {
				t.Errorf("%s offset %s: %d %.80q", base, bad, r.Status, r.Body)
			}
		}
	}
}
