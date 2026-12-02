package handlers_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// A long column stops at 20 cards with "20 of N · See all in the list",
// linking to its section of the list with the board's filters; every
// column's header counts all its cards, Done's "this week"; an opened
// rail is capped the same; the list's status groups carry the anchors
// (VAQ-367).
func TestBoardColumnCap(t *testing.T) {
	e := webtest.New(t)
	p := project(t, e)
	todo, backlog, done := statusID(t, e, "Todo"), statusID(t, e, "Backlog"), statusID(t, e, "Done")
	for i := range board.ColumnCap + 5 {
		ticket(t, e, p, core.TicketInput{Title: fmt.Sprint("todo ", i+1), Tags: []string{"ui"}})
	}
	for i := range board.ColumnCap + 1 {
		ticket(t, e, p, core.TicketInput{Title: fmt.Sprint("idea ", i+1), StatusID: backlog, Tags: []string{"ui"}})
	}
	ticket(t, e, p, core.TicketInput{Title: "finished", StatusID: done, Tags: []string{"ui"}})
	c := e.Client()
	page := c.Get("/p/VAQ/board?tag=ui").Body
	if n := strings.Count(page, "data-card="); n != 2*board.ColumnCap+1 {
		t.Fatalf("%d cards shown", n)
	}
	contains(t, page,
		`<span data-column-count>25</span>`, `<span data-column-count>1 this week</span>`, "Backlog · 21",
		"20 of 25 ·", "20 of 21 ·", "See all in the list",
		`href="/p/VAQ/list?tag=ui#status-`+todo+`"`, `href="/p/VAQ/list?tag=ui#status-`+backlog+`"`)
	lacks(t, page, ">todo 21<", ">idea 21<", "See older in the list", `#status-`+done+`"`)
	// The list shows them all, each status group anchored.
	list := c.Get("/p/VAQ/list?tag=ui").Body
	contains(t, list, ">todo 25<", ">idea 21<", `id="status-`+todo+`"`, `id="status-`+done+`"`)
	// Grouped otherwise, no group is a status's.
	lacks(t, c.Get("/p/VAQ/list?by=priority").Body, `id="status-`)
}
