package handlers_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

const briefLine = "What this project is, who it is for, its constraints and its first architectural choices."

const staleBrief = "The brief changed since you opened it; revision 2 is shown. Saving again replaces it."

// TestBriefPage (VAQ-344): the Brief tab comes first in the project's bar.
// With no brief the page says what one is over the empty editor; a save
// renders it with its revision; an edit elsewhere makes a save from the old
// revision stale (the typed text kept, the brief now above it); an earlier
// revision shows on its own with its changes; an unchanged save writes
// nothing.
func TestBriefPage(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	c := e.Client()

	page := c.Get("/p/VAQ/brief")
	if page.Status != 200 {
		t.Fatalf("%d", page.Status)
	}
	contains(t, page.Body, briefLine, `data-brief-form`, `name="base" value="0"`, `aria-current="page"`, `id="brief"`)
	lacks(t, page.Body, "data-brief-revisions", "Edit brief", "data-plan-cancel")
	// Brief is the bar's first tab, on every project page.
	focus := c.Get("/p/VAQ").Body
	nav := focus[strings.Index(focus, `aria-label="Project"`):]
	if b, f := strings.Index(nav, `href="/p/VAQ/brief"`), strings.Index(nav, `title="Focus"`); b < 0 || f < 0 || b > f {
		t.Fatalf("Brief isn't the first tab: %d %d", b, f)
	}

	r := c.PostHX("/p/VAQ/brief", url.Values{"body": {"## What\n\nA *tracker*."}, "base": {"0"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, `id="brief"`, "<em>tracker</em>", "Revision 1", "Brief · rev 1", "Edit brief", "data-brief-revisions")
	lacks(t, r.Body, "data-brief-form", briefLine)

	// The editor opens in place with the text and its revision.
	ed := c.GetHX("/p/VAQ/brief?edit=1")
	contains(t, ed.Body, `data-brief-form`, `name="base" value="1"`, "A *tracker*.", "data-plan-cancel")

	// Someone else writes revision 2; a save from revision 1 is stale.
	if _, err := e.Deps.Core.SaveBrief(bg, e.Deps.Actor.ID, p.ID, "## What\n\nA tracker, from elsewhere.", 1); err != nil {
		t.Fatal(err)
	}
	before := eventCount(t, e)
	r = c.PostHX("/p/VAQ/brief", url.Values{"body": {"My take."}, "base": {"1"}})
	contains(t, r.Body, staleBrief, "A tracker, from elsewhere.", "My take.", `name="base" value="2"`, `data-brief-form`, `role="alert"`)
	if eventCount(t, e) != before {
		t.Fatal("a stale save wrote an event")
	}
	r = c.PostHX("/p/VAQ/brief", url.Values{"body": {"My take."}, "base": {"2"}})
	contains(t, r.Body, "Revision 3", "My take.", "Brief · rev 3", "data-plan-diff")
	lacks(t, r.Body, staleBrief, "data-brief-form")

	// An unchanged text writes nothing.
	before = eventCount(t, e)
	r = c.PostHX("/p/VAQ/brief", url.Values{"body": {"My take."}, "base": {"3"}})
	lacks(t, r.Body, "data-brief-form")
	if eventCount(t, e) != before {
		t.Fatal("an unchanged brief wrote an event")
	}

	// The revision list links each earlier revision; one reads on its own.
	page = c.Get("/p/VAQ/brief")
	contains(t, page.Body, `href="/p/VAQ/brief?revision=1"`, `href="/p/VAQ/brief?revision=2"`)
	old := c.Get("/p/VAQ/brief?revision=2")
	contains(t, old.Body, "Brief · rev 2", "A tracker, from elsewhere.", "An earlier revision.", "data-plan-diff", "Show the current brief")
	lacks(t, old.Body, "My take.", "Edit brief", `hx-select="#brief"`)
	if r := c.Get("/p/VAQ/brief?revision=9"); r.Status != 303 {
		t.Fatalf("revision 9: %d", r.Status)
	}
	if r := c.Get("/p/VAQ/brief?revision=x"); r.Status != 303 {
		t.Fatalf("revision x: %d", r.Status)
	}

	// A blank brief is refused under the box.
	r = c.PostHX("/p/VAQ/brief", url.Values{"body": {"  "}, "base": {"3"}})
	contains(t, r.Body, "Write the brief.", `aria-invalid="true"`, `data-brief-form`)

	// Without htmx: 303 on success, the page with the editor on a stale save.
	r = c.Post("/p/VAQ/brief", url.Values{"body": {"Via a plain form."}, "base": {"3"}})
	if r.Status != 303 || !strings.HasPrefix(r.Location, "/p/VAQ/brief") {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	r = c.Post("/p/VAQ/brief", url.Values{"body": {"Late."}, "base": {"3"}})
	if r.Status != 409 {
		t.Fatalf("%d", r.Status)
	}
	contains(t, r.Body, "revision 4 is shown", "Late.", "<html")

	// The owner wrote every revision through the page.
	var n int
	if err := e.Deps.DB.QueryRow(`SELECT count(*) FROM events WHERE kind IN ('brief.created','brief.revised') AND actor_id = ? AND ticket_id IS NULL`, e.Deps.Actor.ID).Scan(&n); err != nil || n != 4 {
		t.Fatalf("%d brief events, %v", n, err)
	}
}
