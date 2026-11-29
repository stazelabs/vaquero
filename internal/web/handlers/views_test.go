package handlers_test

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// tileRe is a tile colour, picked from an id (which differs per run).
var tileRe = regexp.MustCompile(`tile-[0-9]`)

// sidebarGolden compares a sidebar, tile colours blanked, with
// testdata/sidebar/name byte for byte, rewriting it with -update.
func sidebarGolden(t *testing.T, name, got string) {
	t.Helper()
	got = tileRe.ReplaceAllString(got, "tile-N")
	path := filepath.Join("testdata", "sidebar", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		i := 0
		for i < len(got) && i < len(want) && got[i] == want[i] {
			i++
		}
		from := max(0, i-80)
		t.Fatalf("sidebar differs from %s at byte %d:\n got …%s…\nwant …%s…", path, i, got[from:min(len(got), i+160)], want[from:min(len(want), i+160)])
	}
}

// TestSidebarViews: with no views the sidebar is byte for byte as it was
// before views (the golden was written before the Views group existed).
func TestSidebarViews(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "One"})
	c := e.Client()
	sidebarGolden(t, "no-views.html", sidebar(t, c.Get("/p/VAQ/list").Body))
}

// viewNamed is the owner's view called name.
func viewNamed(t *testing.T, e *webtest.Env, name string) gen.View {
	t.Helper()
	vs, err := e.Deps.R.ListViews(bg, e.Deps.Actor.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no view %s in %v", name, vs)
	return gen.View{}
}

// saveQuery is the query the page's Save view form posts.
var saveQueryRe = regexp.MustCompile(`<form method="post" action="/views"[^>]*>\s*<input type="hidden" name="query" value="([^"]*)">\s*<input type="hidden" name="from" value="([^"]*)">`)

func saveForm(t *testing.T, page string) (query, from string) {
	t.Helper()
	m := saveQueryRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no Save view form")
	}
	return html.UnescapeString(m[1]), html.UnescapeString(m[2])
}

func TestViewPages(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Tagged x", Tags: []string{"x"}, Priority: 2})
	ticket(t, e, p, core.TicketInput{Title: "Tagged y", Tags: []string{"y"}})
	c := e.Client()

	// Save view from a project's list stores the canonical query with the
	// project's id, and opens the view.
	list := c.Get("/p/VAQ/list?tag=x&by=priority").Body
	contains(t, list, `data-menu="save-view"`, "Save view", ">Name<")
	query, from := saveForm(t, list)
	want := "by=priority&project=" + p.ID + "&tag=x"
	if query != want || from != "/p/VAQ/list?by=priority&tag=x" {
		t.Fatalf("form posts %q from %q, want %q", query, from, want)
	}
	r := c.Post("/views", url.Values{"name": {"Bugs"}, "query": {"tag=x&project=" + p.ID + "&by=priority"}, "from": {from}})
	v := viewNamed(t, e, "Bugs")
	if r.Status != http.StatusSeeOther || r.Location != "/views/"+v.ID || v.Query != want {
		t.Fatalf("%d %q stored %q", r.Status, r.Location, v.Query)
	}
	page := c.Follow(r).Body
	contains(t, page, "View Bugs saved.", "Bugs", `data-card="VAQ-1"`, `data-list-project="view:`+v.ID+`"`, "Rename", "Delete view",
		`data-confirm="Delete the view Bugs? Its tickets stay as they are."`)
	lacks(t, page, `data-card="VAQ-2"`, "Showing changes to this view.")

	// A query in the address overrides the stored one, and Save changes
	// stores it.
	page = c.Get("/views/" + v.ID + "?project=" + p.ID + "&tag=y").Body
	contains(t, page, "Showing changes to this view.", "Save changes", `href="/views/`+v.ID+`"`, `data-card="VAQ-2"`)
	lacks(t, page, `data-card="VAQ-1"`)
	r = c.Post("/views/"+v.ID, url.Values{"query": {"tag=y&project=" + p.ID}})
	if r.Status != http.StatusSeeOther || r.Location != "/views/"+v.ID {
		t.Fatalf("save changes: %d %q", r.Status, r.Location)
	}
	page = c.Follow(r).Body
	contains(t, page, "View Bugs saved.", `data-card="VAQ-2"`)
	lacks(t, page, "Showing changes to this view.")
	if v = viewNamed(t, e, "Bugs"); v.Query != "project="+p.ID+"&tag=y" {
		t.Fatalf("stored %q", v.Query)
	}

	// Rename.
	r = c.Post("/views/"+v.ID, url.Values{"name": {"Triage"}})
	if r.Status != http.StatusSeeOther || r.Location != "/views/"+v.ID {
		t.Fatalf("rename: %d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "View Triage renamed.")
	// A refused rename re-renders the page with the menu open.
	r = c.Post("/views/"+v.ID, url.Values{"name": {" "}})
	if r.Status != http.StatusUnprocessableEntity {
		t.Fatalf("refused rename: %d", r.Status)
	}
	contains(t, r.Body, `data-menu="view-actions" open`, "Name the view.", `aria-invalid="true"`)

	// A refused name re-renders the list it came from, the menu open with
	// core's message and the name kept.
	r = c.Post("/views", url.Values{"name": {"triage"}, "query": {want}, "from": {from}})
	if r.Status != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate name: %d", r.Status)
	}
	contains(t, r.Body, `data-menu="save-view" open`, "You have a view called Triage.", `value="triage"`, `data-card="VAQ-1"`)
	r = c.Post("/views", url.Values{"name": {""}, "query": {""}, "from": {"/list"}})
	if r.Status != http.StatusUnprocessableEntity {
		t.Fatalf("blank name from /list: %d", r.Status)
	}
	contains(t, r.Body, `data-menu="save-view" open`, "Name the view.")

	// Delete.
	r = c.Post("/views/"+v.ID+"/delete", nil)
	if r.Status != http.StatusSeeOther || r.Location != "/list" {
		t.Fatalf("delete: %d %q", r.Status, r.Location)
	}
	// /list with one project goes on to its list; the toast waits for it.
	if next := c.Follow(r); next.Status != http.StatusFound || next.Location != "/p/VAQ/list" {
		t.Fatalf("after delete: %d %q", next.Status, next.Location)
	} else {
		contains(t, c.Follow(next).Body, "View Triage deleted.")
	}

	// An unknown id goes home.
	r = c.Get("/views/" + v.ID)
	if r.Status != http.StatusSeeOther || r.Location != "/" {
		t.Fatalf("unknown: %d %q", r.Status, r.Location)
	}
	contains(t, c.Follow(r).Body, "That no longer exists.")
	if r := c.Post("/views/"+v.ID, url.Values{"name": {"X"}}); r.Status != http.StatusSeeOther || r.Location != "/" {
		t.Fatalf("POST unknown: %d %q", r.Status, r.Location)
	}

	// A view whose projects are all deleted says so, and never widens.
	oth, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: "Other", Query: "project=" + oth.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Deps.Core.DeleteProject(bg, e.Deps.Actor.ID, oth.ID, "OTH"); err != nil {
		t.Fatal(err)
	}
	page = c.Get("/views/" + gone.ID).Body
	contains(t, page, "This view&#39;s projects are gone.")
	lacks(t, page, `data-card="VAQ-`)

	// A view over two projects is a spanning list on the view's address.
	oth2, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "TWO", Name: "Two"})
	if err != nil {
		t.Fatal(err)
	}
	ticket(t, e, oth2, core.TicketInput{Title: "Over there"})
	both, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: "Both", Query: "project=" + oth2.ID + "&project=" + p.ID})
	if err != nil {
		t.Fatal(err)
	}
	page = c.Get("/views/" + both.ID).Body
	contains(t, page, `data-card="VAQ-1"`, `data-card="TWO-1"`, "Projects: TWO, VAQ")
	lacks(t, page, `href="/list?`, "Showing changes to this view.")
	// Paging and refreshes carry the filter, so they read what the page shows.
	contains(t, page, `hx-get="/views/`+both.ID+`?project=`)
}

// The sidebar's Views group lists the owner's views by name, case folded,
// the current one marked, with one more query per page and none on a
// fragment.
func TestSidebarViewsListed(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	var ids = map[string]string{}
	for _, n := range []string{"beta", "Alpha", "Gamma"} {
		v, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: n, Query: "project=" + p.ID})
		if err != nil {
			t.Fatal(err)
		}
		ids[n] = v.ID
	}
	cdb := &navCountingDB{DBTX: e.DB.R, name: "ListViews"}
	e.Deps.R = gen.New(cdb)
	e.Rebuild()
	c := e.Client()
	before := cdb.count()
	side := sidebar(t, c.Get("/views/"+ids["beta"]).Body)
	if n := cdb.count() - before; n != 1 {
		t.Errorf("the view page read views %d times, want 1 (the sidebar)", n)
	}
	contains(t, side, ">Views</h2>", `href="/views/`+ids["beta"]+`" data-current aria-current="page"`)
	a, b, g := strings.Index(side, ">Alpha<"), strings.Index(side, ">beta<"), strings.Index(side, ">Gamma<")
	if !(a >= 0 && a < b && b < g) {
		t.Fatalf("views at %d %d %d, want Alpha, beta, Gamma", a, b, g)
	}
	if l, v, pr := strings.Index(side, `href="/live"`), strings.Index(side, ">Views</h2>"), strings.Index(side, ">Projects</h2>"); !(l < v && v < pr) {
		t.Fatalf("Live at %d, Views at %d, Projects at %d", l, v, pr)
	}
	before = cdb.count()
	c.Get("/p/VAQ/board/fragment")
	if n := cdb.count() - before; n != 0 {
		t.Errorf("a fragment read views %d times", n)
	}
	before = cdb.count()
	c.Get("/p/VAQ/list")
	if n := cdb.count() - before; n != 1 {
		t.Errorf("the list read views %d times, want 1", n)
	}
}

// Each view event has its sentence on the activity page.
func TestViewEventsWorded(t *testing.T) {
	e := webtest.New(t)
	v, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: "Bugs", Query: "tag=bug"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.UpdateView(bg, e.Deps.Actor.ID, v.ID, core.ViewPatch{Name: new("Triage")}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.UpdateView(bg, e.Deps.Actor.ID, v.ID, core.ViewPatch{Query: new("tag=ui")}); err != nil {
		t.Fatal(err)
	}
	if err := e.Deps.Core.DeleteView(bg, e.Deps.Actor.ID, v.ID); err != nil {
		t.Fatal(err)
	}
	page := e.Client().Get("/activity").Body
	contains(t, page, "saved the view Bugs", "renamed the view Bugs to Triage", "changed the view Triage", "deleted the view Triage")
}

// Deleting a view that is already gone (a second tab, a double post) lands
// on the list with a toast, and a live refresh of a gone view's page
// neither reloads it nor queues a toast for the next page: it answers 204
// with the toast in place, so it can't race a delete's own redirect.
func TestViewDeleteGone(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	c := e.Client()
	v, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: "Bugs", Query: "tag=x"})
	if err != nil {
		t.Fatal(err)
	}
	if r := c.Post("/views/"+v.ID+"/delete", nil); r.Status != http.StatusSeeOther || r.Location != "/list" {
		t.Fatalf("delete: %d %q", r.Status, r.Location)
	}
	r := c.Post("/views/"+v.ID+"/delete", nil)
	if r.Status != http.StatusSeeOther || r.Location != "/list" {
		t.Fatalf("second delete: %d %q, want 303 to /list", r.Status, r.Location)
	}
	next := c.Follow(r)
	if next.Status == http.StatusFound {
		next = c.Follow(next)
	}
	contains(t, next.Body, "That no longer exists.")

	hx := c.GetHX("/views/" + v.ID + "?tag=x")
	if hx.Status != http.StatusNoContent || hx.Header.Get("HX-Refresh") != "" || hx.Header.Get("HX-Redirect") != "" {
		t.Fatalf("refresh of a gone view: %d refresh %q redirect %q", hx.Status, hx.Header.Get("HX-Refresh"), hx.Header.Get("HX-Redirect"))
	}
	if strings.Contains(strings.Join(hx.Header.Values("Set-Cookie"), ";"), "vq_flash") {
		t.Fatal("the refresh queued a toast for the next page")
	}
	contains(t, hx.Header.Get("HX-Trigger"), `"vq:toast"`, "That no longer exists.")
}

// TestViewEmptyPostKeepsQuery: a POST with neither name nor query changes
// nothing, so it can't widen a view to every project (AB-R8).
func TestViewEmptyPostKeepsQuery(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	v, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: "Mine", Query: "project=" + p.ID + "&tag=x"})
	if err != nil {
		t.Fatal(err)
	}
	r := e.Client().Post("/views/"+v.ID, url.Values{})
	if r.Status != http.StatusSeeOther || r.Location != "/views/"+v.ID {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	if got := viewNamed(t, e, "Mine"); got.Query != v.Query {
		t.Fatalf("stored %q, want %q", got.Query, v.Query)
	}
}

// TestViewBareQueryOverrides: a bare ? in the address is an empty filter
// that overrides the stored one (AB-R28): every ticket, shown as a change.
func TestViewBareQueryOverrides(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "Tagged", Tags: []string{"x"}})
	ticket(t, e, p, core.TicketInput{Title: "Plain"})
	v, err := e.Deps.Core.CreateView(bg, e.Deps.Actor.ID, core.ViewInput{Name: "X", Query: "tag=x"})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	stored := c.Get("/views/" + v.ID).Body
	contains(t, stored, `data-card="VAQ-1"`)
	lacks(t, stored, `data-card="VAQ-2"`, "Showing changes to this view.")
	bare := c.Get("/views/" + v.ID + "?").Body
	contains(t, bare, `data-card="VAQ-1"`, `data-card="VAQ-2"`, "Showing changes to this view.")
}
