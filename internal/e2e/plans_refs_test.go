//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// TestE2EPlanAndReferencesWritten (VAQ-175): a plan written and edited on
// the Plan tab ("Plan · rev 2" in the tab), a stale save keeping the typed
// text, and a reference added on the References tab ("References 1").
func TestE2EPlanAndReferencesWritten(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "PLN")
	tk := f.ticket("Plan me", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/PLN-1")

	p.click(`[role="tab"][data-tab="plan"]`)
	p.click(`[data-plan-edit]`)
	p.until(`document.activeElement && document.activeElement.matches("#plan [data-plan-form] textarea")`)
	p.typeInto(`#plan textarea`, "Step one.")
	n := p.srv.requests("GET /t/PLN-1")
	p.click(`[data-plan-form] button[type="submit"]`)
	p.until(`!document.querySelector("[data-plan-form]") && document.getElementById("plan").textContent.includes("Step one.") && document.getElementById("tab-plan").textContent.includes("rev 1")`)
	// The save's own event refreshes the live parts through the stream;
	// Edit plan is clicked once that has landed.
	p.srv.waitRequests(t, "GET /t/PLN-1", n)
	p.until(`!document.querySelector("[data-live].htmx-request")`)

	// A live refresh doesn't close an editor with nothing typed yet.
	p.click(`[data-plan-edit]`)
	p.until(`!!document.querySelector("[data-plan-form]")`)
	if _, err := env.Deps.Core.SavePlan(context.Background(), env.Deps.Actor.ID, tk.ID, "Step one, by an agent.", 1); err != nil {
		t.Fatal(err)
	}
	// The stream tells the page; the open editor is busy, so #plan is
	// flagged to refresh later and stays as it is.
	p.until(`document.getElementById("plan").hasAttribute("data-vq-deferred") && !!document.querySelector("[data-plan-form]")`)

	// The save from revision 1 is refused and keeps the typed text.
	p.typeInto(`#plan textarea`, " Then two.")
	p.click(`[data-plan-form] button[type="submit"]`)
	p.until(`document.getElementById("plan").textContent.includes("revision 2 is shown. Saving again replaces it.") && document.querySelector("#plan textarea").value.endsWith(" Then two.") && document.querySelector('#plan input[name="base"]').value === "2"`)
	p.click(`[data-plan-form] button[type="submit"]`)
	p.until(`!document.querySelector("[data-plan-form]") && document.getElementById("tab-plan").textContent.includes("rev 3")`)
	pl, err := env.Deps.R.GetTicketPlan(context.Background(), tk.ID)
	if err != nil || pl.Revision != 3 {
		t.Fatalf("%+v %v", pl, err)
	}

	// A reference.
	p.click(`[role="tab"][data-tab="references"]`)
	p.click(`details[data-ref-add] summary`)
	p.typeInto(`input[name="target"]`, "https://example.com/spec")
	p.click(`details[data-ref-add] button[type="submit"]`)
	p.until(`document.getElementById("tab-references").textContent.replace(/\s+/g, " ").trim() === "References 1" && document.getElementById("ref-part").textContent.includes("https://example.com/spec")`)
	// A refused one shows under its box.
	p.click(`details[data-ref-add] summary`)
	p.typeInto(`input[name="target"]`, "docs/a.md")
	p.click(`details[data-ref-add] button[type="submit"]`)
	p.until(`!!document.querySelector('#ref-part input[name="target"][aria-invalid="true"]') && document.querySelector('input[name="target"]').value === "docs/a.md"`)
}

// TestE2EPlanAndReferencesWidths: the editor and the form fit at 375, 640,
// 768 and 1280 px, light and dark.
func TestE2EPlanAndReferencesWidths(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "PLW")
	f.ticket("Wide", "Todo")
	for _, width := range []int64{375, 640, 768, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", width, sc), func(t *testing.T) {
				p := open(t, env, width, 900)
				p.scheme(sc)
				p.goTo("/t/PLW-1")
				p.click(`[role="tab"][data-tab="plan"]`)
				p.click(`[data-plan-edit]`)
				p.until(`!!document.querySelector("#plan textarea")`)
				if eval[bool](p, `document.documentElement.scrollWidth > window.innerWidth`) {
					t.Errorf("the plan editor makes the page wide at %d px", width)
				}
				p.click(`[role="tab"][data-tab="references"]`)
				p.click(`details[data-ref-add] summary`)
				p.until(`document.querySelector("details[data-ref-add]").open`)
				if eval[bool](p, `document.documentElement.scrollWidth > window.innerWidth`) {
					t.Errorf("the reference form makes the page wide at %d px", width)
				}
			})
		}
	}
}
