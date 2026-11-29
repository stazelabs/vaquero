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

var priorities = []string{"+ Priority", "Urgent", "High", "Medium", "Low"}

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
// written survives a change made in another tab; a chip saved in a tab
// whose head is held by an open menu is refused with the toast and the
// bar shows the current value; at 375 px the bar wraps with its labels.
func TestE2ETicketFieldsLive(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "LIV")
	tk := f.ticket("Live fields", "Todo", func(in *core.TicketInput) { in.Body = "Before." })
	for _, width := range []int64{375, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", width, sc), func(t *testing.T) {
				p := open(t, env, width, 900)
				p.scheme(sc)
				p2 := open(t, env, width, 900)
				p.goTo("/t/LIV-1")
				p2.goTo("/t/LIV-1")

				// e opens the description's editor with the text now.
				p.key("e")
				p.until(`document.activeElement && document.activeElement.matches("#ticket-desc textarea")`)
				p.typeInto(`#ticket-desc textarea`, " My draft")
				// Another tab changes the priority; the head follows, the
				// draft stays.
				p2.openDetails(`details[data-menu="field-priority"]`)
				prio := 1 + (f.now(tk.ID).Priority % 4)
				p2.click(fmt.Sprintf(`details[data-menu="field-priority"] button[value="%d"]`, prio))
				want := priorities[prio]
				p.until(chip("priority") + ` === ` + js(want))
				if !eval[bool](p, `document.querySelector("#ticket-desc textarea").value.endsWith(" My draft") && document.activeElement.matches("#ticket-desc textarea")`) {
					t.Fatal("the draft was lost in the refresh")
				}
				// Its save is refused, since the ticket changed after the
				// editor opened: the draft stays, now at the current
				// version, and saving again replaces knowingly.
				before := f.now(tk.ID)
				p.click(`[data-desc-form] button[type="submit"]`)
				p.until(toastSays("This ticket changed since you opened it."))
				p.until(`document.querySelector("#ticket-desc textarea").value.endsWith(" My draft") && document.querySelector('[data-desc-form] input[name="version"]').value === "` + fmt.Sprint(before.Version) + `"`)
				if got := f.now(tk.ID); got.Version != before.Version {
					t.Fatal("a stale description was saved")
				}
				eval[bool](p, `(document.getElementById("vq-toast").remove(), true)`)
				p.click(`[data-desc-form] button[type="submit"]`)
				p.until(`!document.querySelector("#ticket-desc textarea") && document.getElementById("ticket-desc").textContent.includes("My draft")`)
				if got := f.now(tk.ID); !strings.HasSuffix(got.Body, " My draft") {
					t.Fatalf("body %q", got.Body)
				}

				// Two tabs, one ticket: p holds its head with a menu open
				// while p2 changes the priority; p's choice is refused.
				p2.goTo("/t/LIV-1")
				p.openDetails(`details[data-menu="field-priority"]`)
				p2.openDetails(`details[data-menu="field-priority"]`)
				theirs := 1 + (f.now(tk.ID).Priority % 4)
				p2.click(fmt.Sprintf(`details[data-menu="field-priority"] button[value="%d"]`, theirs))
				p2.until(chip("priority") + ` === ` + js(priorities[theirs]))
				held := f.now(tk.ID)
				mine := 1 + (theirs % 4)
				p.click(fmt.Sprintf(`details[data-menu="field-priority"] button[value="%d"]`, mine))
				p.until(toastSays("This ticket changed since you opened it."))
				p.until(chip("priority") + ` === ` + js(priorities[theirs]))
				if got := f.now(tk.ID); got.Priority != theirs || got.Version != held.Version {
					t.Fatalf("priority %d version %d, want %d %d", got.Priority, got.Version, theirs, held.Version)
				}
				eval[bool](p, `(document.getElementById("vq-toast").remove(), true)`)

				// The bar wraps with its labels and never scrolls sideways.
				if eval[bool](p, `document.documentElement.scrollWidth > window.innerWidth`) {
					t.Errorf("the page is %d px wide at %d px", eval[int64](p, `document.documentElement.scrollWidth`), width)
				}
				if n := eval[int64](p, `Array.prototype.filter.call(document.querySelectorAll("[data-field-bar] dt"), function (d) { return d.checkVisibility(); }).length`); n != 6 {
					t.Errorf("%d labels shown", n)
				}
				if width == 375 && !eval[bool](p, `(function () { var dts = document.querySelectorAll("[data-field-bar] dt"); return dts[dts.length - 1].getBoundingClientRect().top > dts[0].getBoundingClientRect().top; })()`) {
					t.Error("the bar doesn't wrap at 375 px")
				}
				p.openDetails(`details[data-menu="field-milestone"]`)
				if eval[bool](p, `(function () { var r = document.querySelector('details[data-menu="field-milestone"] > div').getBoundingClientRect(); return r.left < 0 || r.right > window.innerWidth; })()`) {
					t.Error("the milestone menu runs off the screen")
				}
				shot(t, p, "#ticket-head", fmt.Sprintf("ticket-fields-%d-%s", width, sc))
			})
		}
	}
}
