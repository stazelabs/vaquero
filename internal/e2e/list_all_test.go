//go:build e2e

package e2e

import (
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// Lists across projects (VAQ-178, AB-R7): from one project's list the
// Projects menu opens /list over every project, a filter and a grouping
// keep working there, rows show full keys, and taking a project out of the
// list lands on the other's own list.
func TestE2EListAcrossProjects(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				v := newProject(t, env, "VAQ")
				o := newProject(t, env, "OTH")
				urgent := func(in *core.TicketInput) { in.Priority = 1 }
				tagged := func(in *core.TicketInput) { in.Tags = []string{"x"} }
				v.ticket("Vaquero urgent", "Todo", urgent, tagged)
				v.ticket("Vaquero plain", "Todo")
				o.ticket("Other tagged", "In progress", tagged)

				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/p/VAQ/list")
				if got := eval[string](p, `document.querySelector('details[data-menu="projects"] > summary').textContent.trim()`); got != "Projects: VAQ" {
					t.Fatalf("summary %q", got)
				}
				// Projects -> All projects.
				p.openDetails(`details[data-menu="projects"]`)
				p.reloaded(func() { p.click(`details[data-menu="projects"] a[href="/list"]`) }, `location.pathname === "/list"`)
				p.until(`document.querySelector('details[data-menu="projects"] > summary').textContent.indexOf("Projects: All") >= 0`)
				if n := eval[int64](p, `document.querySelectorAll('#list [data-card]').length`); n != 3 {
					t.Fatalf("%d rows across projects", n)
				}
				if !eval[bool](p, `document.querySelector('#list [data-card="OTH-1"]').textContent.indexOf("OTH-1") >= 0`) {
					t.Error("a row doesn't show its full key")
				}
				if eval[bool](p, `!!document.querySelector('details[data-menu="milestone"]')`) {
					t.Error("a Milestone menu on a list across projects")
				}
				// Tag x, then group by priority.
				p.openDetails(`details[data-menu="tags"]`)
				p.reloaded(func() { p.click(`details[data-menu="tags"] a[href*="tag=x"]`) }, `location.search.indexOf("tag=x") >= 0`)
				p.openDetails(`details[data-menu="group"]`)
				p.reloaded(func() { p.click(`details[data-menu="group"] a[href*="by=priority"]`) }, `location.search.indexOf("by=priority") >= 0`)
				if got := eval[string](p, `Array.from(document.querySelectorAll("#list [data-card]")).map(function (c) { return c.dataset.card; }).join(",")`); got != "VAQ-1,OTH-1" {
					t.Fatalf("rows %q", got)
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the list is %d px wide at %d px", sw, w)
				}
				// Take OTH out: back to VAQ's own list, filter kept.
				p.openDetails(`details[data-menu="projects"]`)
				p.reloaded(func() {
					p.click(`details[data-menu="projects"] li[data-menu-item="OTH"] a`)
				}, `location.pathname === "/p/VAQ/list"`)
				if got := eval[string](p, `location.search`); got != "?by=priority&tag=x" {
					t.Errorf("address %q", got)
				}
				p.until(`document.querySelector('details[data-menu="projects"] > summary').textContent.indexOf("Projects: VAQ") >= 0`)
			})
		}
	}
}
