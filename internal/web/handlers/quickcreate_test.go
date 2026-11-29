package handlers_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

type createdTrigger struct {
	Key     string `json:"key"`
	Href    string `json:"href"`
	Message string `json:"message"`
}

func createdOf(t *testing.T, r *webtest.Response) createdTrigger {
	t.Helper()
	var h map[string]createdTrigger
	if err := json.Unmarshal([]byte(r.Header.Get("HX-Trigger")), &h); err != nil {
		t.Fatalf("HX-Trigger %q: %v", r.Header.Get("HX-Trigger"), err)
	}
	return h["vq:created"]
}

func TestQuickCreate(t *testing.T) {
	t.Run("title and project", func(t *testing.T) {
		e := webtest.New(t)
		p := project(t, e)
		r := e.Client().PostHX("/tickets/new", url.Values{"project": {"VAQ"}, "title": {"Quick one"}})
		if r.Status != 204 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		c := createdOf(t, r)
		if c.Key != "VAQ-1" || c.Href != "/t/VAQ-1" || c.Message != "Ticket VAQ-1 created." {
			t.Fatalf("trigger %+v", c)
		}
		var title string
		var prio int
		if err := e.Deps.DB.QueryRow(`SELECT title, priority FROM tickets WHERE project_id = ?`, p.ID).Scan(&title, &prio); err != nil || title != "Quick one" || prio != 0 {
			t.Fatalf("%q %d %v", title, prio, err)
		}
	})
	t.Run("more fields", func(t *testing.T) {
		e := webtest.New(t)
		p := project(t, e)
		ticket(t, e, p, core.TicketInput{Title: "Epic"})
		m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Beta"})
		if err != nil {
			t.Fatal(err)
		}
		r := e.Client().PostHX("/tickets/new", url.Values{
			"project": {"VAQ"}, "title": {"Full"}, "more": {"1"}, "body": {"Details"}, "priority": {"2"},
			"assignee": {e.Deps.Actor.ID}, "milestone": {m.ID}, "tags": {"ui, bug"}, "parent": {"vaq-1"},
		})
		if r.Status != 204 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		page := e.Client().Get("/t/VAQ-2").Body
		contains(t, page, "Full", "Details", "High", "Beta", "ui", "bug", `href="/t/VAQ-1"`)
	})
	t.Run("blank title keeps the project", func(t *testing.T) {
		e := webtest.New(t)
		project(t, e)
		if _, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"}); err != nil {
			t.Fatal(err)
		}
		r := e.Client().PostHX("/tickets/new", url.Values{"project": {"OTH"}, "title": {" "}})
		if r.Status != 422 {
			t.Fatalf("%d", r.Status)
		}
		contains(t, r.Body, "Enter a title.", `id="vq-create-form"`, `<option value="OTH" selected`)
	})
	t.Run("a refusal keeps more fields", func(t *testing.T) {
		e := webtest.New(t)
		project(t, e)
		r := e.Client().PostHX("/tickets/new", url.Values{"project": {"VAQ"}, "title": {""}, "more": {"1"}, "body": {"keep me"}, "tags": {"kept"}})
		if r.Status != 422 {
			t.Fatalf("%d", r.Status)
		}
		contains(t, r.Body, "keep me", `value="kept"`, `name="milestone"`)
	})
	t.Run("unknown or archived project", func(t *testing.T) {
		e := webtest.New(t)
		project(t, e)
		arc, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OLD", Name: "Old"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Deps.Core.SetProjectArchived(bg, e.Deps.Actor.ID, arc.ID, true); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"NOPE", "OLD", ""} {
			r := e.Client().PostHX("/tickets/new", url.Values{"project": {key}, "title": {"x"}})
			if r.Status != 422 {
				t.Fatalf("%q: %d", key, r.Status)
			}
			contains(t, r.Body, "Choose a project.", `value="x"`)
			// With More open the form goes back to its short shape: there
			// is no project to draw the fields for.
			r = e.Client().PostHX("/tickets/new", url.Values{"project": {key}, "title": {"x"}, "more": {"1"}})
			contains(t, r.Body, "Choose a project.", "More fields", `aria-expanded="false"`)
			lacks(t, r.Body, "Fewer fields", `data-create-more-flag value="1"`, `name="more" value="1"`)
		}
		if n := dbCount(t, e, `SELECT count(*) FROM tickets`); n != 0 {
			t.Fatalf("%d tickets", n)
		}
	})
	t.Run("another project's milestone", func(t *testing.T) {
		e := webtest.New(t)
		project(t, e)
		oth, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
		if err != nil {
			t.Fatal(err)
		}
		m, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, oth.ID, core.MilestoneInput{Name: "Theirs"})
		if err != nil {
			t.Fatal(err)
		}
		r := e.Client().PostHX("/tickets/new", url.Values{"project": {"VAQ"}, "title": {"x"}, "more": {"1"}, "milestone": {m.ID}})
		if r.Status != 422 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		if n := dbCount(t, e, `SELECT count(*) FROM tickets`); n != 0 {
			t.Fatalf("%d tickets", n)
		}
	})
	t.Run("cross-site", func(t *testing.T) {
		e := webtest.New(t)
		project(t, e)
		if r := e.Client().PostCrossSite("/tickets/new", url.Values{"project": {"VAQ"}, "title": {"x"}}); r.Status != 403 {
			t.Fatalf("%d", r.Status)
		}
	})
	t.Run("plain post redirects", func(t *testing.T) {
		e := webtest.New(t)
		project(t, e)
		c := e.Client()
		r := c.Post("/tickets/new", url.Values{"project": {"VAQ"}, "title": {"Plain"}})
		if r.Status != 303 || r.Location != "/t/VAQ-1" {
			t.Fatalf("%d %q", r.Status, r.Location)
		}
		contains(t, c.Follow(r).Body, "Ticket VAQ-1 created.")
	})
}

func TestQuickFields(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	if _, err := e.Deps.Core.CreateMilestone(bg, e.Deps.Actor.ID, p.ID, core.MilestoneInput{Name: "Beta"}); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	q := url.Values{"body": {"Keep **this**"}, "priority": {"3"}, "tags": {"a, b"}, "parent": {"VAQ-9"}}
	r := c.Get("/p/VAQ/new/fields?" + q.Encode())
	if r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	contains(t, r.Body, "Todo", "Beta", "Unassigned", "Keep **this**", `value="a, b"`, `value="VAQ-9"`, `<option value="3" selected`)
	lacks(t, r.Body, `name="title"`, `name="tier"`, `name="model"`, "<html")
	on := true
	if _, err := e.Deps.Core.UpdateProject(bg, e.Deps.Actor.ID, p.ID, core.ProjectPatch{Workflow: &on}); err != nil {
		t.Fatal(err)
	}
	contains(t, c.Get("/p/VAQ/new/fields").Body, `name="tier"`, `name="model"`)
}

func TestShellHasQuickCreate(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	ticket(t, e, p, core.TicketInput{Title: "x"})
	arc, err := e.Deps.Core.CreateProject(bg, e.Deps.Actor.ID, core.ProjectInput{Key: "OLD", Name: "Old"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Deps.Core.SetProjectArchived(bg, e.Deps.Actor.ID, arc.ID, true); err != nil {
		t.Fatal(err)
	}
	c := e.Client()
	for _, path := range []string{"/p/VAQ", "/inbox", "/admin", "/t/VAQ-1"} {
		body := c.Get(path).Body
		i := strings.Index(body, `id="vq-create"`)
		if i < 0 {
			t.Fatalf("%s has no #vq-create", path)
		}
		dlg := body[i : i+strings.Index(body[i:], "</dialog>")]
		contains(t, dlg, `<option value="VAQ"`, `action="/tickets/new"`, "Create ticket", "Enter creates it", "More fields", "Full form")
		lacks(t, dlg, `value="OLD"`)
	}
	empty := webtest.New(t)
	lacks(t, empty.Client().Get("/inbox").Body, `id="vq-create"`)
}

func TestTicketNewTitle(t *testing.T) {
	e := webtest.New(t)
	project(t, e)
	contains(t, e.Client().Get("/p/VAQ/new?title=Fix+it").Body, `value="Fix it"`)
}
