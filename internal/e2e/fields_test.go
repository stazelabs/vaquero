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

// chip is the field bar chip name's text (its summary, or the tags' row).
func chip(name string) string {
	return `(function () { var d = document.querySelector('#ticket-head [data-field="` + name + `"]'); if (!d) { return ""; } var s = d.querySelector("summary"); return (d.matches("details") && s ? s : d).textContent.replace(/\s+/g, " ").trim(); })()`
}

const noMenuOpen = `!document.querySelector("details[data-menu][open]")`

func toastSays(msg string) string {
	return `!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf(` + js(msg) + `) >= 0`
}

func (f *fixture) now(id string) gen.Ticket {
	f.t.Helper()
	tk, err := f.env.Deps.R.GetTicket(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return tk
}

// TestE2ETicketFieldsInPlace (VAQ-173): the status changed by a click and
// by s; the title edited with Enter and put back with Escape; s typed in
// the comment box opens nothing and g l still goes to the list (Review
// focus 2); a tag added through the type-ahead.
func TestE2ETicketFieldsInPlace(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "FLD")
	tk := f.ticket("The original title", "Todo")
	f.ticket("Tagged", "", func(in *core.TicketInput) { in.Tags = []string{"backend"} })
	p := open(t, env, 1280, 900)
	p.goTo("/t/FLD-1")

	// Status by a click.
	p.openDetails(`details[data-menu="field-status"]`)
	p.click(`details[data-menu="field-status"] button[value="` + f.status["In progress"].ID + `"]`)
	p.until(chip("status") + ` === "In progress" && ` + noMenuOpen)
	if got := f.now(tk.ID); got.StatusID != f.status["In progress"].ID {
		t.Fatalf("status %s", got.StatusID)
	}
	// Status by s: the menu opens with its current choice focused.
	eval[bool](p, `(document.activeElement.blur(), true)`)
	p.key("s")
	p.until(`document.querySelector('details[data-menu="field-status"]').open && document.activeElement.matches('[data-menu-choice][aria-current]')`)
	p.click(`details[data-menu="field-status"] button[value="` + f.status["Done"].ID + `"]`)
	p.until(chip("status") + ` === "Done"`)
	if got := f.now(tk.ID); got.StatusID != f.status["Done"].ID || got.Version != 3 {
		t.Fatalf("status %s version %d", got.StatusID, got.Version)
	}

	// The title: a click opens its box, Enter saves.
	p.click(`[data-title]`)
	p.until(`document.activeElement && document.activeElement.matches('[data-title-form] input[name="title"]')`)
	eval[bool](p, `(document.activeElement.value = "", true)`)
	p.typeInto(`[data-title-form] input[name="title"]`, "A better title")
	p.key(enter)
	p.until(`!document.querySelector("[data-title]").hidden && document.querySelector("[data-title]").textContent === "A better title"`)
	if got := f.now(tk.ID); got.Title != "A better title" {
		t.Fatalf("title %q", got.Title)
	}
	// Escape puts it back and saves nothing.
	p.click(`[data-title]`)
	p.until(`document.activeElement && document.activeElement.matches('[data-title-form] input')`)
	p.typeInto(`[data-title-form] input[name="title"]`, " never")
	p.key(escape)
	p.until(`!document.querySelector("[data-title]").hidden && document.querySelector("[data-title-form]").hidden && document.querySelector('[data-title-form] input[name="title"]').value === "A better title"`)
	if got := f.now(tk.ID); got.Title != "A better title" || got.Version != 4 {
		t.Fatalf("title %q version %d", got.Title, got.Version)
	}

	// Keys typed in a box are only letters; g l still goes to the list.
	box := `#comments textarea[name="body"]`
	p.typeInto(box, "se")
	if !eval[bool](p, noMenuOpen+` && document.querySelector(`+js(box)+`).value === "se" && !document.querySelector("#ticket-desc textarea")`) {
		t.Fatal("a key typed in the comment box opened something")
	}

	// A tag through the type-ahead: l opens the box, the list fills as
	// you type, Enter adds it.
	eval[bool](p, `(document.querySelector(`+js(box)+`).value = "", document.activeElement.blur(), true)`)
	p.key("l")
	p.until(`document.activeElement && document.activeElement.matches('input[name="add_tag"]')`)
	p.typeInto(`input[name="add_tag"]`, "ba")
	p.until(`!!document.querySelector('#tag-targets option[value="backend"]')`)
	eval[bool](p, `(document.querySelector('input[name="add_tag"]').value = "backend", true)`)
	p.key(enter)
	p.until(`!!document.querySelector('[aria-label="Remove tag backend"]')`)
	// Its × takes it off again.
	p.click(`[aria-label="Remove tag backend"]`)
	p.until(chip("tags") + `.indexOf("+ Tags") >= 0`)

	// g l goes to the list, from the ticket page.
	eval[bool](p, `(document.activeElement.blur(), true)`)
	p.reloaded(func() {
		p.key("g")
		p.key("l")
	}, `location.pathname === "/p/FLD/list"`)
}

// TestE2ETicketFieldsLive (Review focus 1 and 2): a description being
// written follows the page's own changes (a chip, the title) and saves
// with no toast; it survives a change made in another tab, whose save is
// then refused; a chip saved in a tab whose head is held by an open menu
// is refused with the toast and the bar shows the current value.
func TestE2ETicketFieldsLive(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "LIV")
	tk := f.ticket("Live fields", "Todo", func(in *core.TicketInput) { in.Body = "Before." })
	p := open(t, env, 1280, 900)
	p2 := open(t, env, 1280, 900)
	p.goTo("/t/LIV-1")
	p2.goTo("/t/LIV-1")

	// The page's own changes carry an open editor forward: a chip and the
	// title saved while it is open, then the description saves.
	p.key("e")
	p.until(`document.activeElement && document.activeElement.matches("#ticket-desc textarea")`)
	p.typeInto(`#ticket-desc textarea`, " Mine")
	p.openDetails(`details[data-menu="field-priority"]`)
	p.click(`details[data-menu="field-priority"] button[value="3"]`)
	p.until(chip("priority") + ` === "Medium"`)
	p.click(`[data-title]`)
	p.until(`document.activeElement && document.activeElement.matches('[data-title-form] input[name="title"]')`)
	eval[bool](p, `(document.activeElement.value = "Live fields too", true)`)
	p.key(enter)
	p.until(`document.querySelector("[data-title]").textContent === "Live fields too"`)
	p.until(`document.querySelector('[data-desc-form] input[name="version"]').value === "3"`)
	p.click(`[data-desc-form] button[type="submit"]`)
	p.until(`!document.querySelector("#ticket-desc textarea") && document.getElementById("ticket-desc").textContent.includes("Before. Mine")`)
	if eval[bool](p, `!!document.getElementById("vq-toast")`) {
		t.Fatalf("a toast after the page's own changes: %s", eval[string](p, `document.getElementById("vq-toast").textContent`))
	}
	if got := f.now(tk.ID); got.Body != "Before. Mine" || got.Title != "Live fields too" || got.Priority != 3 {
		t.Fatalf("%q %q %d", got.Body, got.Title, got.Priority)
	}

	// e opens the description's editor with the text now.
	p.key("e")
	p.until(`document.activeElement && document.activeElement.matches("#ticket-desc textarea")`)
	p.typeInto(`#ticket-desc textarea`, " My draft")
	// Another tab changes the priority; the head follows, the draft stays.
	p2.goTo("/t/LIV-1")
	p2.openDetails(`details[data-menu="field-priority"]`)
	p2.click(`details[data-menu="field-priority"] button[value="1"]`)
	p.until(chip("priority") + ` === "Urgent"`)
	if !eval[bool](p, `document.querySelector("#ticket-desc textarea").value.endsWith(" My draft") && document.activeElement.matches("#ticket-desc textarea")`) {
		t.Fatal("the draft was lost in the refresh")
	}
	// Its save is refused, since the ticket changed in another tab after
	// the editor opened: the draft stays, now at the current version, and
	// saving again replaces knowingly. Then a chip of the page's own still
	// carries a refused draft forward.
	before := f.now(tk.ID)
	p.click(`[data-desc-form] button[type="submit"]`)
	p.until(toastSays("This ticket changed since you opened it."))
	p.until(`document.querySelector("#ticket-desc textarea").value.endsWith(" My draft") && document.querySelector('[data-desc-form] input[name="version"]').value === "` + fmt.Sprint(before.Version) + `"`)
	// The note stays above the box after the toast fades.
	p.until(`!!document.querySelector('#ticket-desc [role="alert"]') && document.querySelector('#ticket-desc [role="alert"]').textContent.includes("This ticket changed since you opened it.")`)
	if got := f.now(tk.ID); got.Version != before.Version {
		t.Fatal("a stale description was saved")
	}
	p.click(`[data-desc-form] button[type="submit"]`)
	p.until(`!document.querySelector("#ticket-desc textarea") && document.getElementById("ticket-desc").textContent.includes("My draft")`)
	if got := f.now(tk.ID); !strings.HasSuffix(got.Body, " My draft") {
		t.Fatalf("body %q", got.Body)
	}

	// Two tabs, one ticket: p holds its head with a menu open while p2
	// changes the priority; p's choice is refused.
	p2.goTo("/t/LIV-1")
	p.openDetails(`details[data-menu="field-priority"]`)
	p2.openDetails(`details[data-menu="field-priority"]`)
	p2.click(`details[data-menu="field-priority"] button[value="2"]`)
	p2.until(chip("priority") + ` === "High"`)
	held := f.now(tk.ID)
	p.click(`details[data-menu="field-priority"] button[value="4"]`)
	p.until(toastSays("This ticket changed since you opened it."))
	p.until(chip("priority") + ` === "High"`)
	if got := f.now(tk.ID); got.Priority != 2 || got.Version != held.Version {
		t.Fatalf("priority %d version %d, want 2 %d", got.Priority, got.Version, held.Version)
	}
}

// TestE2ETicketFieldsWidths: at 375, 640, 768 and 1280 px, light and
// dark, the field bar keeps its labels, wraps where it must, never scrolls
// sideways, and an open menu stays on the screen.
func TestE2ETicketFieldsWidths(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "WID")
	ms, err := env.Deps.Core.CreateMilestone(context.Background(), env.Deps.Actor.ID, f.project.ID, core.MilestoneInput{Name: "A milestone with a long name"})
	if err != nil {
		t.Fatal(err)
	}
	f.ticket("Fields at every width", "Todo", func(in *core.TicketInput) {
		in.Priority, in.Tags, in.MilestoneID = 2, []string{"backend", "ui"}, ms.ID
	})
	for _, width := range []int64{375, 640, 768, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", width, sc), func(t *testing.T) {
				p := open(t, env, width, 900)
				p.scheme(sc)
				p.goTo("/t/WID-1")
				if eval[bool](p, `document.documentElement.scrollWidth > window.innerWidth`) {
					t.Errorf("the page is %d px wide at %d px", eval[int64](p, `document.documentElement.scrollWidth`), width)
				}
				if n := eval[int64](p, `Array.prototype.filter.call(document.querySelectorAll("[data-field-bar] dt"), function (d) { return d.checkVisibility(); }).length`); n != 6 {
					t.Errorf("%d labels shown", n)
				}
				if width == 375 && !eval[bool](p, `(function () { var dts = document.querySelectorAll("[data-field-bar] dt"); return dts[dts.length - 1].getBoundingClientRect().top > dts[0].getBoundingClientRect().top; })()`) {
					t.Error("the bar doesn't wrap at 375 px")
				}
				for _, m := range []string{"field-status", "field-milestone", "field-add_tag"} {
					sel := `details[data-menu="` + m + `"]`
					p.openDetails(sel)
					if eval[bool](p, `(function () { var r = document.querySelector('`+sel+` > div').getBoundingClientRect(); return r.left < 0 || r.right > window.innerWidth; })()`) {
						t.Errorf("the %s menu runs off the screen", m)
					}
					if m == "field-milestone" {
						shot(t, p, "#ticket-head", fmt.Sprintf("ticket-fields-%d-%s", width, sc))
					}
					p.key(escape)
					p.until(`!document.querySelector('` + sel + `').open`)
				}
			})
		}
	}
}

// TestE2EFieldBarListLinks (AA-R8): the status menu opens by click and by
// s, ends with "All in Todo →" that Tab reaches and Enter follows to the
// list with its chip; a tag's name opens the list filtered by it.
func TestE2EFieldBarListLinks(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "LNK")
	f.ticket("Linked", "Todo", func(in *core.TicketInput) { in.Tags = []string{"backend"} })
	f.ticket("Other", "In progress")
	const link = `details[data-menu="field-status"] a[data-menu-list]`
	for _, how := range []string{"click", "key"} {
		p := open(t, env, 1280, 900)
		p.goTo("/t/LNK-1")
		if how == "click" {
			p.openDetails(`details[data-menu="field-status"]`)
		} else {
			eval[bool](p, `(document.activeElement.blur(), true)`)
			p.key("s")
			p.until(`document.querySelector('details[data-menu="field-status"]').open`)
		}
		if got := eval[string](p, `document.querySelector('`+link+`').textContent`); got != "All in Todo →" {
			t.Fatalf("%s: item %q", how, got)
		}
		// Tab from the current choice through the others to the link.
		p.until(`document.activeElement.matches('[data-menu-choice]')`)
		for i := 0; i < 12 && !eval[bool](p, `document.activeElement.matches('[data-menu-list]')`); i++ {
			p.key("\t")
		}
		p.until(`document.activeElement.matches('[data-menu-list]')`)
		p.reloaded(func() { p.key(enter) }, `location.pathname === "/p/LNK/list" && !!document.querySelector("[data-filter-bar]")`)
		p.until(`document.body.textContent.indexOf("Status: Todo") >= 0 && document.body.textContent.indexOf("Other") < 0`)
	}
	p := open(t, env, 1280, 900)
	p.goTo("/t/LNK-1")
	p.reloaded(func() { p.click(`[data-field="tags"] a[title="All tagged backend"]`) }, `location.search === "?tag=backend"`)
	p.until(`document.body.textContent.indexOf("Tag: backend") >= 0`)
}

// TestE2EFieldBarListLinkFits: with a set milestone and assignee, each open
// menu's list item stays inside the screen at every width, in both themes.
func TestE2EFieldBarListLinkFits(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "FIT")
	ms, err := env.Deps.Core.CreateMilestone(context.Background(), env.Deps.Actor.ID, f.project.ID, core.MilestoneInput{Name: "A fairly long milestone name for the menu"})
	if err != nil {
		t.Fatal(err)
	}
	f.ticket("Fits", "Todo", func(in *core.TicketInput) { in.MilestoneID, in.AssigneeID = ms.ID, env.Deps.Actor.ID })
	for _, width := range []int64{375, 640, 768, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", width, sc), func(t *testing.T) {
				p := open(t, env, width, 900)
				p.scheme(sc)
				p.goTo("/t/FIT-1")
				for _, m := range []string{"field-status", "field-assignee", "field-milestone"} {
					sel := `details[data-menu="` + m + `"]`
					p.openDetails(sel)
					if eval[bool](p, `(function () { var a = document.querySelector('`+sel+` a[data-menu-list]'); if (!a) { return true; } var r = a.getBoundingClientRect(), m = document.querySelector('`+sel+` > div').getBoundingClientRect(); return r.width === 0 || r.left < 0 || r.right > window.innerWidth || r.right > m.right + 1 || a.scrollWidth > a.clientWidth + 1; })()`) {
						t.Errorf("the %s list item runs outside its menu", m)
					}
					p.key(escape)
					p.until(`!document.querySelector('` + sel + `').open`)
				}
			})
		}
	}
}
