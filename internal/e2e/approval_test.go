//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-160: a todo with the workflow on says what it needs, asks for plan
// approval, is asked again after an edit makes the waiting approval stale,
// is approved from the page and reads Ready (on the board too), at phone and desktop
// widths, light and dark, with no sideways scroll.
func TestE2EAskAndApprove(t *testing.T) {
	for _, w := range []int64{375, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "APP")
				ctx := context.Background()
				if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
					t.Fatal(err)
				}
				tk := f.ticket("Build it", "", func(in *core.TicketInput) { in.Tier = "light" })
				if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "The plan.", 0); err != nil {
					t.Fatal(err)
				}
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/t/APP-1")
				p.until(`document.querySelector("[data-readiness]").textContent.includes("Ask for plan approval.")`)
				p.reloaded(func() { p.click(`[data-readiness] button[type=submit]`) }, `!!document.querySelector("[data-ticket-decisions] [data-decision]")`)
				// Ruling R-Q14: edited while the approval waits, Approve is
				// refused, and Ask again replaces it with one that approves.
				body := "The plan, with rails."
				if _, err := env.Deps.Core.PatchTicket(ctx, env.Deps.Actor.ID, tk.ID, core.TicketPatch{Body: &body}, 0); err != nil {
					t.Fatal(err)
				}
				p.goTo("/t/APP-1")
				// The refusal shows in the card, in place.
				p.click(`[data-ticket-decisions] [data-decision] button[value="Approve"]`)
				p.until(`!!document.querySelector("[data-ticket-decisions] [data-decision] [data-card-error]") && document.querySelector("[data-ticket-decisions] [data-decision] [data-card-error]").textContent.includes("ask again.")`)
				p.reloaded(func() { p.click(`[data-ask-again] button[type=submit]`) },
					`document.body.textContent.includes("Asked again for approval") && !!document.querySelector("[data-ticket-decisions] [data-decision]")`)
				// Answered in place: the card leaves and readiness reads Ready.
				// At 375 px the card sits where Ask again's toast is drawn, so
				// the toast goes first, as the owner would close it.
				eval[bool](p, `(document.getElementById("vq-toast") && document.getElementById("vq-toast").remove(), true)`)
				p.click(`[data-ticket-decisions] [data-decision] button[value="Approve"]`)
				p.until(`!document.querySelector("[data-ticket-decisions] [data-decision]") && document.querySelector("[data-readiness]").textContent.includes("Ready")`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the page is %d px wide at %d px", sw, w)
				}
				p.goTo("/p/APP/board")
				p.until(`!!document.querySelector('[data-card="APP-1"][data-ready]')`)
			})
		}
	}
}

// VAQ-210: the readiness block follows changes like the plan does. A ticket
// page open on Ready reads the change a new plan revision makes, without a
// reload. An answered approval gone stale offers "Ask for approval" (ledger
// ruling, VAQ-210).
func TestReadinessFollowsPlan(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "APP")
	ctx := context.Background()
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Build it", "", func(in *core.TicketInput) { in.Tier = "light" })
	if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "The plan.", 0); err != nil {
		t.Fatal(err)
	}
	p := open(t, env, 1280, 900)
	p.goTo("/t/APP-1")
	p.until(`document.querySelector("[data-readiness]").textContent.includes("Ask for plan approval.")`)
	p.reloaded(func() { p.click(`[data-readiness] button[type=submit]`) }, `!!document.querySelector("[data-ticket-decisions] [data-decision]")`)
	p.click(`[data-ticket-decisions] [data-decision] button[value="Approve"]`)
	p.until(`!document.querySelector("[data-ticket-decisions] [data-decision]") && document.querySelector("[data-readiness]").textContent.includes("Ready")`)
	if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "The plan, revised.", 1); err != nil {
		t.Fatal(err)
	}
	p.until(`document.querySelector("#readiness").textContent.includes("Changed since approval: the plan. Ask again.") && !!document.querySelector('#readiness form[action="/t/APP-1/approval/ask"] button')`)
}

// VAQ-210, VAQ-172: a note typed in the ticket page's decision card
// survives a refresh that comes after focus has left the field, and the
// part refreshes once the note is cleared.
func TestReadinessKeepsUnsentNote(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "APP")
	ctx := context.Background()
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Build it", "", func(in *core.TicketInput) { in.Tier = "light" })
	if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "The plan.", 0); err != nil {
		t.Fatal(err)
	}
	p := open(t, env, 1280, 900)
	p.goTo("/t/APP-1")
	p.until(`document.querySelector("[data-readiness]").textContent.includes("Ask for plan approval.")`)
	p.reloaded(func() { p.click(`[data-readiness] button[type=submit]`) }, `!!document.querySelector("[data-ticket-decisions] [data-decision]")`)
	card := `[data-ticket-decisions] [data-decision]`
	// The ask's toast sits over the bottom of the window, where the card
	// can land; it is not what this test is about.
	eval[bool](p, `(document.getElementById("vq-toast") && document.getElementById("vq-toast").remove(), true)`)
	p.openDetails(card + " details[data-note]")
	note := card + ` textarea[name="note"]`
	p.typeInto(note, "keep me")
	eval[bool](p, `(window.vqBlock = document.getElementById("ticket-decisions"), document.activeElement.blur(), true)`)
	if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "The plan, revised.", 1); err != nil {
		t.Fatal(err)
	}
	p.until(`document.getElementById("plan").textContent.includes("revised")`)
	if !eval[bool](p, `window.vqBlock.isConnected && document.getElementById("ticket-decisions") === window.vqBlock && document.querySelector(`+js(note)+`).value === "keep me"`) {
		t.Fatalf("the note was lost: %s", eval[string](p, `document.getElementById("ticket-decisions").textContent`))
	}
	// Clearing it and leaving the field lets the held refresh through.
	p.do(focus(note))
	eval[bool](p, `(document.querySelector(`+js(note)+`).value = "", document.activeElement.blur(), true)`)
	p.until(`document.getElementById("ticket-decisions") !== window.vqBlock && document.querySelector(` + js(note) + `).value === ""`)
}
