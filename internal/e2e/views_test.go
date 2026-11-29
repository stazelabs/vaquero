//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// Saved views (VAQ-178, AB-R9): save a filtered list across projects, find
// it in the sidebar (the drawer at 375 px), open it, change a filter and
// Save changes, rename it, then delete it through the confirm dialog
// (Cancel first posts nothing).
func TestE2ESavedViews(t *testing.T) {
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
				wide := func(when string) {
					t.Helper()
					if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
						t.Errorf("%s: the page is %d px wide at %d px", when, sw, w)
					}
				}
				rows := func() string {
					return eval[string](p, `Array.from(document.querySelectorAll("#list [data-card]")).map(function (c) { return c.dataset.card; }).join(",")`)
				}
				toast := func(want string) {
					t.Helper()
					p.until(`!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf(` + js(want) + `) >= 0`)
				}
				drawer := w < 768
				sidebarLink := `#vq-sidebar [data-nav-views] a`
				openSidebar := func() {
					t.Helper()
					if drawer {
						p.click(`[data-menu-button]`)
						p.until(`document.querySelector("#vq-sidebar").checkVisibility()`)
					}
				}

				// Save a filtered list across both projects.
				p.goTo("/list?tag=x")
				if got := rows(); got != "VAQ-1,OTH-1" && got != "OTH-1,VAQ-1" {
					t.Fatalf("rows %q", got)
				}
				p.openDetails(`details[data-menu="save-view"]`)
				p.until(`document.activeElement === document.getElementById("f-view-name")`)
				wide("Save view open")
				p.typeInto("#f-view-name", "Tagged")
				p.reloaded(func() { p.key("\r") }, `location.pathname.indexOf("/views/") === 0`)
				toast("View Tagged saved.")
				id := strings.TrimPrefix(eval[string](p, `location.pathname`), "/views/")
				if got := eval[string](p, `document.querySelector("[data-view-header] h1").textContent`); got != "Tagged" {
					t.Fatalf("view header %q", got)
				}
				wide("the view")

				// It is in the sidebar, marked; open it from another page.
				p.goTo("/p/VAQ")
				openSidebar()
				if got := eval[string](p, `document.querySelector(`+js(sidebarLink)+`).textContent.trim()`); got != "Tagged" {
					t.Fatalf("sidebar view %q", got)
				}
				p.reloaded(func() { p.click(sidebarLink) }, `location.pathname === "/views/`+id+`"`)
				if !eval[bool](p, `document.querySelector(`+js(sidebarLink)+`).hasAttribute("data-current")`) {
					t.Error("the view isn't marked in the sidebar")
				}
				if got := rows(); !strings.Contains(got, "VAQ-1") || !strings.Contains(got, "OTH-1") || strings.Contains(got, "VAQ-2") {
					t.Fatalf("view rows %q", got)
				}

				// Change a filter: the address shows it; Save changes keeps it.
				p.openDetails(`details[data-menu="priority"]`)
				p.reloaded(func() { p.click(`details[data-menu="priority"] a[href*="priority=1"]`) }, `location.search.indexOf("priority=1") >= 0`)
				p.until(`!!document.querySelector("[data-view-changes]")`)
				if got := rows(); got != "VAQ-1" {
					t.Fatalf("changed rows %q", got)
				}
				wide("showing changes")
				p.reloaded(func() { p.click(`[data-view-changes] button[type="submit"]`) }, `location.pathname === "/views/`+id+`" && location.search === ""`)
				toast("View Tagged saved.")
				if eval[bool](p, `!!document.querySelector("[data-view-changes]")`) {
					t.Error("still showing changes after Save changes")
				}
				if got := rows(); got != "VAQ-1" {
					t.Fatalf("saved rows %q", got)
				}
				saved, err := env.DB.RQ.GetView(context.Background(), gen.GetViewParams{ID: id, ActorID: env.Deps.Actor.ID})
				if err != nil || !strings.Contains(saved.Query, "priority=1") {
					t.Fatalf("stored %q %v", saved.Query, err)
				}

				// Rename.
				p.openDetails(`details[data-menu="view-actions"]`)
				p.until(`document.activeElement === document.getElementById("f-view-rename")`)
				wide("view menu open")
				eval[bool](p, `(document.getElementById("f-view-rename").value = "", true)`)
				p.typeInto("#f-view-rename", "Urgent x")
				p.reloaded(func() { p.key("\r") }, `document.querySelector("[data-view-header] h1").textContent === "Urgent x"`)
				toast("View Urgent x renamed.")

				// Delete: Cancel posts nothing, then Confirm deletes it.
				p.recordSubmits()
				del := `details[data-menu="view-actions"] form[data-confirm] button`
				p.openDetails(`details[data-menu="view-actions"]`)
				p.click(del)
				p.until(`document.getElementById("vq-confirm").open`)
				if msg := eval[string](p, `document.querySelector("[data-confirm-message]").textContent`); msg != "Delete the view Urgent x? Its tickets stay as they are." {
					t.Errorf("confirm asks %q", msg)
				}
				p.click(`[data-confirm-cancel]`)
				p.until(`!document.getElementById("vq-confirm").open`)
				if n := eval[int](p, `window.vqPosts`); n != 0 || p.srv.requests("POST /views/"+id+"/delete") != 0 {
					t.Fatalf("Cancel posted the delete (%d submits)", n)
				}
				if !eval[bool](p, `document.querySelector('details[data-menu="view-actions"]').open`) {
					p.openDetails(`details[data-menu="view-actions"]`)
				}
				p.click(del)
				p.until(`document.getElementById("vq-confirm").open`)
				p.reloaded(func() { p.click(`[data-confirm-ok]`) }, `location.pathname === "/list"`)
				toast("View Urgent x deleted.")
				// The delete posted once, and the view page's own live refresh
				// (sent by the delete's event) didn't reload a gone view.
				if n := p.srv.requests("POST /views/" + id + "/delete"); n != 1 {
					t.Errorf("the delete posted %d times", n)
				}
				if eval[bool](p, `!!document.querySelector("#vq-sidebar [data-nav-views]")`) {
					t.Error("the sidebar still lists views")
				}
			})
		}
	}
}
