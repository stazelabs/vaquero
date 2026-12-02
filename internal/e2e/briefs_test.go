//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// TestE2EBriefWritten (VAQ-344): a brief written from the empty page, then
// edited in place ("Brief · rev 2"), with the revision list following.
func TestE2EBriefWritten(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "BRF")
	p := open(t, env, 1280, 900)
	p.goTo("/p/BRF/brief")

	p.until(`!!document.querySelector("[data-brief-empty]") && !!document.querySelector("#brief [data-brief-form] textarea")`)
	p.typeInto(`#brief textarea`, "A tracker for agents.")
	p.click(`[data-brief-form] button[type="submit"]`)
	p.until(`!document.querySelector("[data-brief-form]") && document.getElementById("brief").textContent.includes("A tracker for agents.") && document.getElementById("brief-heading").textContent.includes("rev 1")`)
	p.until(`!document.querySelector("[data-live].htmx-request")`)

	p.click(`[data-brief-edit]`)
	p.until(p.boxFocused("#brief [data-brief-form] textarea"))
	p.typeInto(`#brief textarea`, " One binary.")
	p.click(`[data-brief-form] button[type="submit"]`)
	p.until(`!document.querySelector("[data-brief-form]") && document.getElementById("brief-heading").textContent.includes("rev 2") && document.querySelectorAll("[data-brief-revisions] li").length === 2`)
	b, err := env.Deps.R.GetProjectBrief(context.Background(), f.project.ID)
	if err != nil || b.Revision != 2 || b.Body != "A tracker for agents. One binary." {
		t.Fatalf("%+v %v", b, err)
	}
}

// TestE2EBriefWidths: the page and its editor fit at 375, 640, 768 and
// 1280 px, light and dark, with the Brief tab in the project's bar.
func TestE2EBriefWidths(t *testing.T) {
	env := webtest.New(t)
	newProject(t, env, "BRW")
	for _, width := range []int64{375, 640, 768, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", width, sc), func(t *testing.T) {
				p := open(t, env, width, 900)
				p.scheme(sc)
				p.goTo("/p/BRW/brief")
				p.until(`!!document.querySelector("#brief textarea")`)
				if eval[bool](p, `document.documentElement.scrollWidth > window.innerWidth`) {
					t.Errorf("the brief page is wide at %d px", width)
				}
			})
		}
	}
}
