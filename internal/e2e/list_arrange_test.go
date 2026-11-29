//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The list's Group and Sort menus (VAQ-178, AB-R5, AB-R6): the choices live
// in the address, a live refresh keeps them, and a group's open state
// survives a refresh.
func TestE2EListGroupSort(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "VAQ")
				bot, err := env.Deps.Core.EnsureAgent(context.Background(), env.Deps.Actor.ID, "builder")
				if err != nil {
					t.Fatal(err)
				}
				mine := func(in *core.TicketInput) { in.AssigneeID = env.Deps.Actor.ID }
				bots := func(in *core.TicketInput) { in.AssigneeID = bot.ID }
				pri := func(n int64) func(*core.TicketInput) { return func(in *core.TicketInput) { in.Priority = n } }
				f.ticket("Low mine", "Todo", mine, pri(4))
				f.ticket("Urgent mine", "Todo", mine, pri(1))
				f.ticket("High bot", "Todo", bots, pri(2))
				f.ticket("Loose", "Todo")
				f.ticket("Shipped", "Done")

				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/p/VAQ/list")
				if got := eval[string](p, `document.querySelector('details[data-menu="group"] > summary').textContent.trim()`); got != "Group: Status" {
					t.Fatalf("group summary %q", got)
				}

				// Group -> Assignee.
				p.openDetails(`details[data-menu="group"]`)
				p.reloaded(func() { p.click(`details[data-menu="group"] a[href*="by=assignee"]`) }, `location.search.indexOf("by=assignee") >= 0`)
				// Sort -> Priority.
				p.openDetails(`details[data-menu="sort"]`)
				p.reloaded(func() { p.click(`details[data-menu="sort"] a[href*="sort=priority"]`) }, `location.search.indexOf("sort=priority") >= 0`)
				p.until(`document.querySelector('details[data-menu="group"] > summary').textContent.indexOf("Group: Assignee") >= 0 && document.querySelector('details[data-menu="sort"] > summary').textContent.indexOf("Sort: Priority") >= 0`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the list is %d px wide at %d px", sw, w)
				}
				// Groups: the owner and builder by name, Unassigned, then Done.
				groups := `Array.from(document.querySelectorAll("#list details[data-list-group]")).map(function (d) { return d.dataset.listGroup.replace(/:.*/, ""); }).join(",")`
				if got := eval[string](p, groups); got != "assignee,assignee,assignee,done" {
					t.Fatalf("groups %q", got)
				}
				// Within the owner's group, Urgent before Low.
				first := eval[string](p, `document.querySelector('#list details[data-list-group="assignee:`+env.Deps.Actor.ID+`"] [data-card]').dataset.card`)
				if first != "VAQ-2" {
					t.Errorf("first of the owner's group = %s, want VAQ-2 (urgent)", first)
				}

				// Close a group, then a live refresh keeps the choices and the closed group.
				mineGroup := `#list details[data-list-group="assignee:` + env.Deps.Actor.ID + `"]`
				p.toggled(mineGroup, func() { p.click(mineGroup + " > summary") })
				p.until(`!document.querySelector(` + js(mineGroup) + `).open`)
				f.ticket("Arrives live", "Todo", bots)
				p.until(`document.getElementById("list").textContent.indexOf("Arrives live") >= 0`)
				if got := eval[string](p, `location.search`); got != "?by=assignee&sort=priority" {
					t.Errorf("address %q", got)
				}
				if eval[bool](p, `document.querySelector(`+js(mineGroup)+`).open`) {
					t.Error("the live refresh reopened a closed group")
				}
				if got := eval[string](p, groups); got != "assignee,assignee,assignee,done" {
					t.Errorf("groups after the refresh %q", got)
				}
			})
		}
	}
}
