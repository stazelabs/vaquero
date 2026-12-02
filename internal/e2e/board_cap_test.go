//go:build e2e

package e2e

import (
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// A capped column's "See all in the list" opens the list, with the
// board's filter, at its status's group: opened and scrolled to, even
// when this browser remembers it closed, and what it remembers is left as
// it was (VAQ-367).
func TestColumnCapOpensItsListSection(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "CAP")
	for i := range board.ColumnCap + 5 {
		f.ticket(fmt.Sprint("To do ", i+1), "")
	}
	for i := range board.ColumnCap + 2 {
		f.ticket(fmt.Sprint("Done ", i+1), "Done")
	}
	p := open(t, env, 1280, 600)
	todo := `details[data-list-group="` + f.status["Todo"].ID + `"]`
	done := `details[data-list-group="` + f.status["Done"].ID + `"]`
	remembered := `window.localStorage.getItem("vq:list-groups:CAP")`

	// Fold Todo in the list: this browser remembers it closed.
	p.goTo("/p/CAP/list")
	p.toggled(todo, func() { p.click(todo + ` > summary`) })
	before := eval[string](p, remembered)
	if before != `{"`+f.status["Todo"].ID+`":false}` {
		t.Fatalf("remembered %s", before)
	}

	for _, c := range []struct {
		name, group string
		total       int
	}{{"Todo", todo, board.ColumnCap + 5}, {"Done", done, board.ColumnCap + 2}} {
		p.goTo("/p/CAP/board?priority=0")
		link := `section[aria-label="` + c.name + `"] [data-column-more] a`
		if got := eval[string](p, `document.querySelector(`+js(`section[aria-label="`+c.name+`"] [data-column-more]`)+`).textContent.replace(/\s+/g, " ").trim()`); got != fmt.Sprintf("20 of %d · See all in the list", c.total) {
			t.Fatalf("%s: %q", c.name, got)
		}
		id := f.status[c.name].ID
		p.reloaded(func() { p.click(link) }, `location.pathname === "/p/CAP/list" && location.search === "?priority=0" && location.hash === "#status-`+id+`"`)
		p.until(isOpen(c.group) + ` && document.querySelectorAll(` + js(c.group+` [data-card]`) + fmt.Sprintf(`).length === %d`, c.total))
		// Scrolled to: the group's header is in view.
		p.until(`(function () { var r = document.querySelector(` + js(c.group+` > summary`) + `).getBoundingClientRect(); return r.top >= 0 && r.bottom <= window.innerHeight; })()`)
		if got := eval[string](p, remembered); got != before {
			t.Fatalf("%s: remembered %s, was %s", c.name, got, before)
		}
	}

	// A live refresh keeps the named group open; the list without the
	// name opens Todo closed, as remembered.
	p.goTo("/p/CAP/list#status-" + f.status["Todo"].ID)
	p.until(isOpen(todo))
	eval[bool](p, `(function () { document.getElementById("list").vqOld = true; return true; })()`)
	f.ticket("Arrives live", "")
	p.until(`!document.getElementById("list").vqOld && document.getElementById("list").textContent.indexOf("Arrives live") >= 0`)
	if !eval[bool](p, isOpen(todo)) {
		t.Fatal("the named group closed on a live refresh")
	}
	p.goTo("/p/CAP/list")
	p.until(`!` + isOpen(todo))
}
