//go:build e2e

package e2e

import (
	"context"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The final review's I3 (ruling V-R37): the tab counts, the Work log tab
// and its newest-entry line, References and Links follow vq:change, through
// the head's one refresh (hx-select-oob), so one change is still one
// request per live part (V-R13).
func TestE2ETabsFollowChanges(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "LTB")
	tk := f.ticket("Watch it", "Todo")
	f.ticket("Other", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/LTB-1")
	tab := func(name string) string {
		return `document.getElementById("tab-` + name + `").textContent.replace(/\s+/g, " ").trim()`
	}
	p.until(tab("work-log") + ` === "Work log" && !document.querySelector("[data-latest-work]")`)
	parts := eval[int](p, `document.querySelectorAll('[data-live][hx-get="/t/LTB-1"]').length`)
	n := p.srv.requests("GET /t/LTB-1")

	ctx := context.Background()
	if _, err := env.Deps.Core.AddWorkLog(ctx, env.Deps.Actor.ID, tk.ID, "Built the first half."); err != nil {
		t.Fatal(err)
	}
	p.until(tab("work-log") + ` === "Work log 1" && document.getElementById("work-log").textContent.includes("Built the first half.") && !!document.querySelector("[data-latest-work]") && document.querySelector("[data-latest-work]").textContent.includes("Built the first half.")`)
	p.until(`!document.querySelector("[data-live].htmx-request")`)
	if got := p.srv.requests("GET /t/LTB-1") - n; got != parts {
		t.Errorf("one change made %d requests, want %d (one per live part)", got, parts)
	}
	if !eval[bool](p, tab("history")+` !== "History"`) {
		t.Error("the History count didn't move")
	}

	// References and Links.
	if _, err := env.Deps.Core.AddRef(ctx, env.Deps.Actor.ID, tk.ID, core.RefInput{Kind: "spec", Target: "https://example.com/spec"}); err != nil {
		t.Fatal(err)
	}
	p.until(tab("references") + ` === "References 1" && document.getElementById("ref-part").textContent.includes("https://example.com/spec")`)
	if _, err := env.Deps.Core.AddLink(ctx, env.Deps.Actor.ID, tk.ID, "relates", core.TicketKey{Project: "LTB", Number: 2}); err != nil {
		t.Fatal(err)
	}
	p.until(tab("links") + ` === "Links 1" && document.getElementById("links").textContent.includes("LTB-2")`)

	// A comment moves the Comments count.
	if _, err := env.Deps.Core.AddComment(ctx, env.Deps.Actor.ID, tk.ID, "Looks right."); err != nil {
		t.Fatal(err)
	}
	p.until(tab("comments") + ` === "Comments 1"`)
}

// An open Add reference form with typed text holds the head's refresh: the
// text stays, and the refresh lands once it is cleared.
func TestE2ERefFormHoldsTheRefresh(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "LTB")
	tk := f.ticket("Watch it", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/LTB-1")
	p.click(`[role="tab"][data-tab="references"]`)
	p.click(`details[data-ref-add] summary`)
	p.typeInto(`input[name="target"]`, "https://example.com/typed")
	if _, err := env.Deps.Core.AddWorkLog(context.Background(), env.Deps.Actor.ID, tk.ID, "Logged."); err != nil {
		t.Fatal(err)
	}
	p.until(`document.getElementById("ticket-head").hasAttribute("data-vq-deferred")`)
	if !eval[bool](p, `document.querySelector('#ref-part input[name="target"]').value === "https://example.com/typed" && document.querySelector("details[data-ref-add]").open`) {
		t.Fatal("the refresh replaced the reference being typed")
	}
	eval[bool](p, `(document.activeElement.value = "", document.activeElement.blur(), document.querySelector("details[data-ref-add]").open = false, true)`)
	p.until(`document.getElementById("tab-work-log").textContent.includes("1")`)
}
