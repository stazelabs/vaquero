package handlers_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

const stalePlan = "The plan changed since you opened it; revision 2 is shown. Saving again replaces it."

// TestPlanSaveWeb (VAQ-175): the plan is written on the ticket page. The
// first save is revision 1; a save from a stale base keeps what was typed,
// shows the current revision and the sentence, and saving again with the
// new base is revision 3; an unchanged text writes nothing.
func TestPlanSaveWeb(t *testing.T) {
	e := webtest.New(t)
	tk := ticket(t, e, project(t, e), core.TicketInput{Title: "Plan me"})
	c := e.Client()

	// The Write a plan button, then the editor read from the server.
	page := c.Get("/t/VAQ-1")
	contains(t, page.Body, "No plan yet.", "Write a plan")
	ed := c.GetHX("/t/VAQ-1?edit=plan")
	contains(t, ed.Body, `name="body"`, `name="base" value="0"`, `data-plan-form`)

	r := c.PostHX("/t/VAQ-1/plan", url.Values{"body": {"First draft."}, "base": {"0"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, `id="plan"`, "First draft.", "Revision 1", "Edit plan", "Plan · rev 1", `hx-swap-oob="true"`)
	lacks(t, r.Body, `data-plan-form`)

	// Someone else (an agent, the API) writes revision 2.
	if _, err := e.Deps.Core.SavePlan(bg, e.Deps.Actor.ID, tk.ID, "Second, from elsewhere.", 1); err != nil {
		t.Fatal(err)
	}
	before := eventCount(t, e)
	r = c.PostHX("/t/VAQ-1/plan", url.Values{"body": {"My edit of rev one."}, "base": {"1"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, stalePlan, "Second, from elsewhere.", "My edit of rev one.", `name="base" value="2"`, `data-plan-form`)
	if eventCount(t, e) != before {
		t.Fatal("a stale save wrote an event")
	}

	r = c.PostHX("/t/VAQ-1/plan", url.Values{"body": {"My edit of rev one."}, "base": {"2"}})
	contains(t, r.Body, "Revision 3", "My edit of rev one.", "Plan · rev 3")
	lacks(t, r.Body, stalePlan, `data-plan-form`)
	pl, err := e.Deps.R.GetTicketPlan(bg, tk.ID)
	if err != nil || pl.Revision != 3 {
		t.Fatalf("%+v %v", pl, err)
	}

	// An unchanged text writes nothing and closes the editor.
	before = eventCount(t, e)
	r = c.PostHX("/t/VAQ-1/plan", url.Values{"body": {"My edit of rev one."}, "base": {"3"}})
	if r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	lacks(t, r.Body, `data-plan-form`)
	contains(t, r.Body, "Revision 3")
	if eventCount(t, e) != before {
		t.Fatal("an unchanged plan wrote an event")
	}

	// The saved revisions' events are the owner's.
	var n int
	if err := e.Deps.DB.QueryRow(`SELECT count(*) FROM events WHERE kind IN ('plan.created','plan.revised') AND actor_id = ?`, e.Deps.Actor.ID).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d plan events by the owner, %v", n, err)
	}

	// A blank plan is refused under the box, 200 for htmx.
	r = c.PostHX("/t/VAQ-1/plan", url.Values{"body": {"  "}, "base": {"3"}})
	contains(t, r.Body, "Write the plan.", `aria-invalid="true"`, `data-plan-form`)

	// Without htmx: 303 on success, the page with the editor on a stale save.
	r = c.Post("/t/VAQ-1/plan", url.Values{"body": {"Via a plain form."}, "base": {"3"}})
	if r.Status != 303 || !strings.HasPrefix(r.Location, "/t/VAQ-1") {
		t.Fatalf("%d %q", r.Status, r.Location)
	}
	r = c.Post("/t/VAQ-1/plan", url.Values{"body": {"Late."}, "base": {"3"}})
	if r.Status != 409 {
		t.Fatalf("%d", r.Status)
	}
	contains(t, r.Body, "revision 4 is shown", "Late.", "<html")
}

// A first plan written from a page opened before anyone else wrote one
// (base 0 while a plan exists) is refused like any stale save: the note,
// the plan now, the typed text kept and the base at the current revision.
func TestPlanSaveWebStaleFromNone(t *testing.T) {
	e := webtest.New(t)
	tk := ticket(t, e, project(t, e), core.TicketInput{Title: "Plan me"})
	for i, body := range []string{"Theirs, one.", "Theirs, two."} {
		if _, err := e.Deps.Core.SavePlan(bg, e.Deps.Actor.ID, tk.ID, body, int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	before := eventCount(t, e)
	r := e.Client().PostHX("/t/VAQ-1/plan", url.Values{"body": {"Mine, from nothing."}, "base": {"0"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, stalePlan, "Theirs, two.", "Mine, from nothing.", `name="base" value="2"`, `data-plan-form`, `role="alert"`)
	if eventCount(t, e) != before {
		t.Fatal("a stale save wrote an event")
	}
}

// TestPlanSaveWebWorkflowOff: plans exist whatever the workflow, so the
// editor works with it off.
func TestPlanSaveWebWorkflowOff(t *testing.T) {
	e := webtest.New(t)
	ticket(t, e, project(t, e), core.TicketInput{Title: "x"})
	r := e.Client().PostHX("/t/VAQ-1/plan", url.Values{"body": {"Plan."}, "base": {"0"}})
	contains(t, r.Body, "Revision 1")
}
