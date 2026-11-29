//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp/kb"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// selectedTab is the selected tab's name in the tab group sel.
func selectedTab(sel string) string {
	return `(function () { var t = document.querySelector(` + js(sel+` [role="tab"][aria-selected="true"]`) + `); return t ? t.getAttribute("data-tab") : ""; })()`
}

// shown is whether the tab panel name is shown.
func shown(name string) string {
	return `document.querySelector('[data-tab-panel="` + name + `"]').checkVisibility()`
}

const linkCopiedToast = `!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf("Link copied.") >= 0`

// TestE2ETicketPageTabs (VAQ-173): #plan in the address opens the Plan
// tab; choosing a tab shows its panel alone and writes its hash; the
// newest work log line opens the Work log tab; Copy link in the "…" menu
// copies the address without its hash and says "Link copied."; at 375,
// 640, 768 and 1280 px, light and dark, and no sideways scroll.
func TestE2ETicketPageTabs(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TAB")
	tk := f.ticket("A ticket with tabs", "")
	f.ticket("Another", "")
	ctx := context.Background()
	if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "## Approach\n\nRead the *spec*.", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.AddLink(ctx, env.Deps.Actor.ID, tk.ID, "relates", core.TicketKey{Project: "TAB", Number: 2}); err != nil {
		t.Fatal(err)
	}
	agent, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.AddWorkLog(ctx, agent.ID, tk.ID, "e2e green, opening for review"); err != nil {
		t.Fatal(err)
	}
	for _, width := range []int64{375, 640, 768, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", width, sc), func(t *testing.T) {
				p := open(t, env, width, 900)
				p.scheme(sc)
				p.clipboard(browser.PermissionSettingGranted)

				// The address's hash opens its tab, the others hidden.
				p.goTo("/t/TAB-1#plan")
				p.until(selectedTab("#ticket-doc") + ` === "plan"`)
				p.until(shown("plan"))
				for _, other := range []string{"description", "references", "links"} {
					if eval[bool](p, shown(other)) {
						t.Errorf("%s shows beside the Plan tab", other)
					}
				}
				if !eval[bool](p, `document.querySelector("#plan").textContent.includes("Read the spec.")`) {
					t.Error("the Plan tab lacks the plan")
				}
				// The conversation keeps its default.
				p.until(selectedTab("#ticket-talk") + ` === "comments" && ` + shown("comments"))
				shot(t, p, "main", fmt.Sprintf("ticket-page-%d-%s", width, sc))
				if eval[bool](p, `document.documentElement.scrollWidth > window.innerWidth`) {
					t.Errorf("the page is %d px wide at %d px", eval[int64](p, `document.documentElement.scrollWidth`), width)
				}

				// A click writes its hash.
				p.click(`#ticket-doc [role="tab"][data-tab="links"]`)
				p.until(`location.hash === "#links" && ` + shown("links") + ` && !` + shown("plan"))
				if !eval[bool](p, `document.querySelector('[data-tab-panel="links"]').textContent.includes("Another")`) {
					t.Error("the Links tab lacks its link")
				}

				// The newest work log line opens the Work log tab.
				p.click(`[data-latest-work]`)
				p.until(`location.hash === "#work-log" && ` + shown("work-log") + ` && !` + shown("comments"))

				// Copy link copies the address without its hash.
				p.writeClipboard("before")
				p.openDetails(`details[data-menu="ticket-more"]`)
				p.click(`[data-copy-link]`)
				p.until(linkCopiedToast)
				if got, want := p.readClipboard(), env.Server.URL+"/t/TAB-1"; got != want {
					t.Fatalf("Copy link put %q on the clipboard, want %q", got, want)
				}
				if eval[bool](p, `document.querySelector('details[data-menu="ticket-more"]').open`) {
					t.Error("the menu stays open after Copy link")
				}

				// The menu fits on the screen.
				p.openDetails(`details[data-menu="ticket-more"]`)
				if w := eval[int64](p, `document.documentElement.scrollWidth`); w > width {
					t.Errorf("with the menu open the page is %d px wide at %d px", w, width)
				}
				if eval[bool](p, `(function () { var r = document.querySelector('details[data-menu="ticket-more"] > div').getBoundingClientRect(); return r.left < 0 || r.right > window.innerWidth; })()`) {
					t.Error("the menu runs off the screen")
				}
			})
		}
	}
}

// TestE2ETicketTabsKeyboard: the arrow keys, Home and End move between a
// group's tabs (wrapping round), each panel takes the focus with Tab, and
// an address's hash is read in any case (#Plan).
func TestE2ETicketTabsKeyboard(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TAB")
	f.ticket("Keys", "")
	p := open(t, env, 1280, 900)
	p.goTo("/t/TAB-1#Plan")
	p.until(selectedTab("#ticket-doc") + ` === "plan" && ` + shown("plan"))
	focused := `(document.activeElement && document.activeElement.getAttribute("data-tab"))`
	eval[bool](p, `(document.getElementById("tab-plan").focus(), true)`)
	for _, step := range []struct{ key, want string }{
		{kb.ArrowRight, "references"},
		{kb.End, "links"},
		{kb.ArrowRight, "description"},
		{kb.ArrowLeft, "links"},
		{kb.Home, "description"},
	} {
		p.key(step.key)
		p.until(selectedTab("#ticket-doc") + ` === ` + js(step.want) + ` && ` + focused + ` === ` + js(step.want) + ` && ` + shown(step.want))
	}
	if got := eval[string](p, `document.querySelector('[data-tab-panel="description"]').getAttribute("tabindex")`); got != "0" {
		t.Errorf("the panel's tabindex is %q, want 0", got)
	}
}
