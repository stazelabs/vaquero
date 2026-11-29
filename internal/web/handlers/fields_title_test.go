package handlers_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// TestFieldsStaleTitleKeepsDraft (VAQ-253): a stale title save answers the
// head with the title box open, at the current version, the current title
// under it, and the toast. Nothing is written. The box's value is the
// title now and what was typed is its data-draft, which app.js puts in on
// settle, so the box counts as edited (the draft carry and the busy rule)
// and Escape puts back the title.
func TestFieldsStaleTitleKeepsDraft(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	tk := ticket(t, e, p, core.TicketInput{Title: "Original"})
	if _, err := e.Deps.Core.UpdateTicket(bg, e.Deps.Actor.ID, tk.ID, core.TicketInput{Title: "Theirs", StatusID: tk.StatusID}); err != nil {
		t.Fatal(err)
	}
	before := eventCount(t, e)
	r := fields(t, e, e.Client(), "VAQ-1", url.Values{"title": {"My draft"}, "version": {"1"}})
	if !strings.Contains(r.Header.Get("HX-Trigger"), "This ticket changed since you opened it.") {
		t.Fatalf("HX-Trigger %q", r.Header.Get("HX-Trigger"))
	}
	head := r.Body[strings.Index(r.Body, `id="ticket-head"`):]
	form := head[strings.Index(head, "data-title-form"):]
	form = form[:strings.Index(form, "</form>")]
	contains(t, form, `value="Theirs"`, `data-draft="My draft"`, `name="version" value="2"`)
	lacks(t, form[:strings.Index(form, ">")], "hidden")
	contains(t, head, "data-title-current", "Current title: Theirs")
	if got := ticketNow(t, e, tk.ID); got.Title != "Theirs" || got.Version != 2 {
		t.Fatalf("%+v", got)
	}
	if eventCount(t, e) != before {
		t.Fatal("a stale save wrote an event")
	}
	// Saving again, now at the current version, replaces knowingly.
	r = fields(t, e, e.Client(), "VAQ-1", url.Values{"title": {"My draft"}, "version": {"2"}})
	lacks(t, r.Body, "data-title-current", "data-draft")
	if got := ticketNow(t, e, tk.ID); got.Title != "My draft" {
		t.Fatalf("%+v", got)
	}
}
