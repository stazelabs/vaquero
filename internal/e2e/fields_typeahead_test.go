//go:build e2e

package e2e

import (
	"context"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-255: Escape on a type-ahead whose save was refused puts back the
// ticket's real value, not the refused text, and the head then follows
// live changes again: the restored box holds no unsent text.
func TestEscapeRestoresTypeAhead(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TYP")
	parent := f.ticket("Parent", "")
	child := f.ticket("Child", "", func(in *core.TicketInput) { in.ParentID = parent.ID })
	f.ticket("Grandchild", "", func(in *core.TicketInput) { in.ParentID = child.ID })
	p := open(t, env, 1280, 900)
	p.goTo("/t/TYP-2")

	box := `#f-parent`
	val := func(sel string) string { return eval[string](p, `document.querySelector("`+sel+`").value`) }
	refuse := func(typed, msg string) {
		p.openDetails(`details[data-menu="field-parent"]`)
		p.do(focus(box))
		eval[bool](p, `(document.querySelector("#f-parent").value = `+js(typed)+`, true)`)
		p.click(`details[data-menu="field-parent"] button[type="submit"]`)
		p.until(`!!document.querySelector("#f-parent-error") && document.querySelector("#f-parent-error").textContent.indexOf(` + js(msg) + `) >= 0`)
		if got := val(box); got != typed {
			t.Fatalf("after the refusal the box holds %q, want %q", got, typed)
		}
		p.key(escape)
		p.until(`!document.querySelector('details[data-menu="field-parent"]').open && document.querySelector("#f-parent").value === "TYP-1"`)
		p.openDetails(`details[data-menu="field-parent"]`)
		if got := val(box); got != "TYP-1" {
			t.Fatalf("after Escape the box holds %q, want TYP-1", got)
		}
		p.key(escape)
		p.until(`!document.querySelector('details[data-menu="field-parent"]').open`)
	}
	// A change made elsewhere reaches the head once focus has left it.
	live := func(prio int64, label string) {
		eval[bool](p, `(document.activeElement && document.activeElement.blur(), true)`)
		if _, err := env.Deps.Core.PatchTicket(context.Background(), env.Deps.Actor.ID, child.ID, core.TicketPatch{Priority: &prio}, 0); err != nil {
			t.Fatal(err)
		}
		p.until(chip("priority") + ` === "` + label + `"`)
	}
	refuse("TYP-50", "No ticket TYP-50.")
	live(2, "High")
	refuse("TYP-3", "That ticket is a sub-ticket of this one.")
	live(3, "Medium")

	// A second click on the chip closes it and restores too.
	p.openDetails(`details[data-menu="field-parent"]`)
	eval[bool](p, `(document.querySelector("#f-parent").value = "junk", true)`)
	p.click(`details[data-menu="field-parent"] summary`)
	p.until(`!document.querySelector('details[data-menu="field-parent"]').open && document.querySelector("#f-parent").value === "TYP-1"`)
	if got := val(box); got != "TYP-1" {
		t.Fatalf("after a second click the box holds %q", got)
	}

	// Tags: a refused tag, then Escape, leaves the box empty.
	p.openDetails(`details[data-menu="field-add_tag"]`)
	eval[bool](p, `(document.querySelector("#f-add_tag").value = "a\u0001b", true)`)
	p.click(`details[data-menu="field-add_tag"] button[type="submit"]`)
	p.until(`!!document.querySelector("#f-add_tag-error")`)
	p.key(escape)
	p.until(`!document.querySelector('details[data-menu="field-add_tag"]').open && document.querySelector("#f-add_tag").value === ""`)
	p.openDetails(`details[data-menu="field-add_tag"]`)
	if got := val("#f-add_tag"); got != "" {
		t.Fatalf("the tags box holds %q after Escape", got)
	}
	p.key(escape)
	p.until(`!document.querySelector('details[data-menu="field-add_tag"]').open`)
	live(4, "Low")
}
