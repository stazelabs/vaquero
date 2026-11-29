package handlers_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

func arrangedList(t *testing.T) (*webtest.Env, string) {
	t.Helper()
	e := webtest.New(t)
	p := project(t, e)
	bot, err := e.Deps.Core.EnsureAgent(bg, e.Deps.Actor.ID, "builder")
	if err != nil {
		t.Fatal(err)
	}
	done := statusID(t, e, "Done")
	ticket(t, e, p, core.TicketInput{Title: "plain"})
	ticket(t, e, p, core.TicketInput{Title: "urgent mine", Priority: 1, AssigneeID: e.Deps.Actor.ID})
	ticket(t, e, p, core.TicketInput{Title: "high bot", Priority: 2, AssigneeID: bot.ID})
	for range 60 {
		ticket(t, e, p, core.TicketInput{Title: "finished", StatusID: done})
	}
	return e, done
}

func TestListArranged(t *testing.T) {
	e, _ := arrangedList(t)
	c := e.Client()
	body := c.Get("/p/VAQ/list?by=priority&sort=assignee").Body
	order := []string{`data-list-group="priority:1"`, `data-list-group="priority:2"`, `data-list-group="priority:0"`, `data-list-group="done"`}
	last := -1
	for _, o := range order {
		i := strings.Index(body, o)
		if i < 0 || i < last {
			t.Fatalf("%s at %d after %d", o, i, last)
		}
		last = i
	}
	contains(t, body, "Group: Priority", "Sort: Assignee", "Urgent", "High", "No priority")
	lacks(t, body, `data-list-group="priority:3"`)
	// The done group is closed and paged by its id.
	if strings.Count(body, `data-card="VAQ-`) != 53 {
		t.Fatalf("%d rows, want 3 open and 50 finished", strings.Count(body, `data-card="VAQ-`))
	}
	contains(t, body, "group=done", "by=priority")
	page := c.Get("/p/VAQ/list?by=priority&sort=assignee&group=done&offset=50").Body
	if n := strings.Count(page, `data-card="VAQ-`); n != 10 || strings.Contains(page, "<html") {
		t.Fatalf("page: %d rows", n)
	}
	// A refresh that says 100 are shown renders every finished ticket.
	if n := strings.Count(c.Get("/p/VAQ/list?by=priority&shown=done:100").Body, `data-card="VAQ-`); n != 63 {
		t.Fatalf("%d rows after a refresh at 100", n)
	}
	// An open group isn't paged; an unknown one answers nothing.
	for _, q := range []string{"group=priority:1&offset=0", "group=nope&offset=0", "group=done&offset=500"} {
		if r := c.Get("/p/VAQ/list?by=priority&" + q); r.Status != 200 || strings.TrimSpace(r.Body) != "" {
			t.Errorf("%s: %d %.80q", q, r.Status, r.Body)
		}
	}
	// By assignee: names, then Unassigned.
	as := c.Get("/p/VAQ/list?by=assignee").Body
	contains(t, as, "Group: Assignee", "Unassigned", "builder")
	if strings.Index(as, "builder") > strings.Index(as, "Unassigned") {
		t.Error("Unassigned isn't last")
	}
	// Focus and the board ignore both, and their tabs don't carry them.
	for _, path := range []string{"/p/VAQ", "/p/VAQ/board"} {
		b := c.Get(path + "?by=priority&sort=assignee").Body
		lacks(t, b, "Group: ", "by=priority", "sort=assignee")
	}
	lacks(t, c.Get("/p/VAQ/list?by=priority&sort=assignee").Body, `href="/p/VAQ/board?`)
}

func TestListDefaultUnchanged(t *testing.T) {
	e, done := arrangedList(t)
	c := e.Client()
	nonce := regexp.MustCompile(`nonce="[^"]*"`)
	get := func(q string) string { return nonce.ReplaceAllString(c.Get("/p/VAQ/list"+q).Body, "") }
	plain := get("")
	contains(t, plain, `data-list-group="`+done+`"`, "Group: Status", "Sort: Board order")
	for _, q := range []string{"by=status&sort=bogus", "by=bogus", "sort=board"} {
		if got := get("?" + q); got != plain {
			t.Errorf("?%s renders differently from the default", q)
		}
	}
	// The default paging by status id still works.
	if n := strings.Count(c.Get("/p/VAQ/list?group="+done+"&offset=50").Body, `data-card="VAQ-`); n != 10 {
		t.Errorf("status paging: %d rows", n)
	}
	// No chip for the arrangement; clearing filters isn't offered for it.
	lacks(t, c.Get("/p/VAQ/list?by=priority&sort=assignee").Body, "Remove filter Group", "Remove filter Sort", "Clear filters")
}
