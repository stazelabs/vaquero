//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// quickWorld is WEB with three tickets and a second project, OTH.
func quickWorld(t *testing.T) (*webtest.Env, *fixture) {
	t.Helper()
	env, f := shortcutsFixture(t)
	if _, err := env.Deps.Core.CreateProject(context.Background(), env.Deps.Actor.ID, core.ProjectInput{Key: "OTH", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	return env, f
}

const (
	createOpen  = `document.getElementById("vq-create").open`
	createShut  = `!document.getElementById("vq-create").open`
	createValue = `document.getElementById("qc-project").value`
)

// Quick create (VAQ-177, AB-R2): c opens it over the page on the page's
// project; Enter creates and the toast links the ticket, the board shows
// the card without a reload.
func TestE2EQuickCreate(t *testing.T) {
	env, _ := quickWorld(t)
	p := open(t, env, 1280, 800)
	p.goTo("/p/WEB/board")
	eval[bool](p, `window.__same = true`)

	p.key("c")
	p.until(createOpen)
	if got := eval[string](p, createValue); got != "WEB" {
		t.Fatalf("project %q", got)
	}
	if !eval[bool](p, `document.activeElement.id === "qc-title"`) {
		t.Fatal("the title doesn't hold focus")
	}
	// c typed in the title is a letter, not the shortcut again.
	p.key("Quick one")
	if got := eval[string](p, `document.getElementById("qc-title").value`); got != "Quick one" {
		t.Fatalf("title %q", got)
	}
	p.key(enter)
	p.until(createShut)
	p.until(`(document.getElementById("vq-toast") || {textContent: ""}).textContent.indexOf("Ticket WEB-4 created.") >= 0`)
	p.until(`!!document.querySelector('[data-card="WEB-4"]')`)
	if !eval[bool](p, `window.__same === true`) {
		t.Fatal("the page reloaded")
	}
	if p.path() != "/p/WEB/board" {
		t.Fatalf("moved to %s", p.path())
	}
	if got := eval[string](p, `document.querySelector("#vq-toast [data-toast-link]").getAttribute("href")`); got != "/t/WEB-4" {
		t.Fatalf("Open links to %q", got)
	}
	p.reloaded(func() { p.click(`#vq-toast [data-toast-link]`) }, `location.pathname === "/t/WEB-4"`)

	// The last project used is chosen where the page has none: create one
	// in OTH, then c on the inbox picks OTH.
	p.goTo("/inbox")
	p.key("c")
	p.until(createOpen)
	if got := eval[string](p, createValue); got != "WEB" {
		t.Fatalf("on the inbox %q", got)
	}
	eval[bool](p, `(function () { var s = document.getElementById("qc-project"); s.value = "OTH"; s.dispatchEvent(new Event("change", {bubbles: true})); return true; })()`)
	p.typeInto("#qc-title", "Elsewhere")
	p.key(enter)
	p.until(createShut)
	p.until(`(document.getElementById("vq-toast") || {textContent: ""}).textContent.indexOf("Ticket OTH-1 created.") >= 0`)
	p.goTo("/inbox")
	p.key("c")
	p.until(createOpen)
	if got := eval[string](p, createValue); got != "OTH" {
		t.Fatalf("the last project used: %q", got)
	}
	p.key(escape)
	p.until(createShut)
}

// A blank title is refused in the dialog, which stays open, focused on it.
func TestE2EQuickCreateRefusal(t *testing.T) {
	env, _ := quickWorld(t)
	p := open(t, env, 1280, 800)
	p.goTo("/p/WEB")
	p.key("c")
	p.until(createOpen)
	p.key(enter)
	p.until(`document.getElementById("vq-create-form").textContent.indexOf("Enter a title.") >= 0`)
	if !eval[bool](p, createOpen) {
		t.Fatal("the dialog closed on a refusal")
	}
	p.until(`document.activeElement.id === "qc-title"`)
	// Typing and trying again works, and a reopened dialog starts clean.
	p.key("Second try")
	p.key(enter)
	p.until(createShut)
	p.key("c")
	p.until(createOpen)
	if got := eval[string](p, `document.getElementById("qc-title").value`); got != "" {
		t.Fatalf("title %q on reopening", got)
	}
	if eval[bool](p, `document.getElementById("vq-create-form").textContent.indexOf("Enter a title.") >= 0`) {
		t.Fatal("the old refusal is still there")
	}
}

// More fields keeps the description when the project changes, and a refusal
// keeps what was typed in them.
func TestE2EQuickCreateMoreFields(t *testing.T) {
	env, _ := quickWorld(t)
	p := open(t, env, 1280, 800)
	p.goTo("/p/WEB")
	p.key("c")
	p.until(createOpen)
	p.click(`[data-create-more]`)
	p.until(`!!document.getElementById("qc-body") && !!document.getElementById("qc-milestone")`)
	if got := eval[string](p, `document.querySelector("[data-create-more]").textContent.trim()`); got != "Fewer fields" {
		t.Fatalf("button %q", got)
	}
	p.typeInto("#qc-body", "Keep me")
	p.typeInto("#qc-tags", "ui")
	n := p.srv.requests("GET /p/OTH/new/fields")
	eval[bool](p, `(function () { var s = document.getElementById("qc-project"); s.value = "OTH"; s.dispatchEvent(new Event("change", {bubbles: true})); return true; })()`)
	p.srv.waitRequests(t, "GET /p/OTH/new/fields", n)
	p.until(`document.getElementById("qc-body").value === "Keep me" && document.getElementById("qc-tags").value === "ui"`)
	if got := eval[string](p, `document.querySelector("[data-create-full]").getAttribute("href")`); got != "/p/OTH/new" {
		t.Fatalf("Full form links to %q", got)
	}
	p.typeInto("#qc-title", "Hello")
	if got := eval[string](p, `document.querySelector("[data-create-full]").getAttribute("href")`); got != "/p/OTH/new?title=Hello" {
		t.Fatalf("Full form links to %q", got)
	}
	// A refused parent keeps the typed description and the open fields.
	p.typeInto("#qc-parent", "OTH-99")
	p.key(enter)
	p.until(`document.getElementById("vq-create-form").textContent.indexOf("No ticket OTH-99.") >= 0`)
	if !eval[bool](p, `document.getElementById("qc-body").value === "Keep me" && document.getElementById("qc-title").value === "Hello"`) {
		t.Fatal("a refusal lost the typed text")
	}
	p.click(`[data-create-more]`)
	// Fewer fields hides them; what was typed stays (VAQ-282).
	p.until(`document.getElementById("vq-create-fields").hidden`)
}

// c typed in a field is a letter; with no project it goes to /projects/new.
func TestE2EQuickCreateKeys(t *testing.T) {
	env, _ := quickWorld(t)
	p := open(t, env, 1280, 800)
	p.goTo("/t/WEB-1")
	p.typeInto("#ticket-talk #comment-body", "c")
	if got := eval[string](p, `document.querySelector("#ticket-talk #comment-body").value`); got != "c" {
		t.Fatalf("comment box %q", got)
	}
	if eval[bool](p, createOpen) {
		t.Fatal("c in a field opened quick create")
	}

	empty := webtest.New(t)
	q := open(t, empty, 1280, 800)
	q.goTo("/inbox")
	if eval[bool](q, `!!document.getElementById("vq-create")`) {
		t.Fatal("a dialog with no project to create in")
	}
	q.reloaded(func() { q.key("c") }, `location.pathname === "/projects/new"`)
}

// The top bar's New ticket opens the dialog on its project; a live refresh
// waits while it is open.
func TestE2EQuickCreateTopBarAndHold(t *testing.T) {
	env, f := quickWorld(t)
	p := open(t, env, 1280, 800)
	p.goTo("/p/WEB/board")
	p.click(`a[data-quick-create]`)
	p.until(createOpen)
	if p.path() != "/p/WEB/board" {
		t.Fatalf("the link was followed: %s", p.path())
	}
	if got := eval[string](p, createValue); got != "WEB" {
		t.Fatalf("project %q", got)
	}
	// A card made elsewhere arrives only after the dialog closes.
	f.ticket("Arrives later", "")
	p.until(`!!document.querySelector("[data-live][data-vq-deferred]")`)
	if eval[bool](p, `!!document.querySelector('[data-card="WEB-4"]')`) {
		t.Fatal("the board refreshed under the open dialog")
	}
	p.key(escape)
	p.until(createShut)
	p.until(`!!document.querySelector('[data-card="WEB-4"]')`)
}

// The dialog fits the viewport at every width and in both schemes.
func TestE2EQuickCreateLayout(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env, _ := quickWorld(t)
				p := open(t, env, w, 800)
				p.scheme(scheme)
				p.goTo("/p/WEB")
				p.key("c")
				p.until(createOpen)
				p.click(`[data-create-more]`)
				p.until(`!!document.getElementById("qc-milestone")`)
				r := p.rect(`#vq-create`)
				if r.Left < 0 || r.Right > float64(w) || r.Top < 0 || r.Bottom > 800 {
					t.Errorf("the dialog spans %.0f-%.0f by %.0f-%.0f at %d px", r.Left, r.Right, r.Top, r.Bottom, w)
				}
				if w == 375 && r.Width < float64(w)-40 {
					t.Errorf("the dialog is %.0f px wide at 375 px, not full width", r.Width)
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the page is %d px wide at %d px", sw, w)
				}
			})
		}
	}
}

// TestE2EQuickCreatePasteAcrossProjects (VAQ-6, AD-R16): an image pasted
// into quick create's description, then the project switched, still creates
// the ticket with its file in the new project: the description shows the
// image and the Attachments list holds it.
func TestE2EQuickCreatePasteAcrossProjects(t *testing.T) {
	img := bytesOf(galleryPNG(t, 40, 20))
	eachSize(t, func(t *testing.T, w int64, sc string) {
		env, _ := quickWorld(t)
		p := openSized(t, env, w, sc)
		p.goTo("/p/WEB")
		p.key("c")
		p.until(createOpen)
		p.click(`[data-create-more]`)
		p.mounted(`#qc-body`)
		p.typeInto(`#qc-body`, "")
		p.pasteFile(`#qc-body`, "quick.png", "image/png", img)
		p.until(`/\!\[quick\.png\]\(\/attachments\/[0-9A-Z]{26}\/quick\.png\)/.test(document.querySelector("#qc-body").value)`)
		draft := eval[string](p, `document.querySelector('#vq-create-form input[name="draft"]').value`)
		n := p.srv.requests("GET /p/OTH/new/fields")
		eval[bool](p, `(function () { var s = document.getElementById("qc-project"); s.value = "OTH"; s.dispatchEvent(new Event("change", {bubbles: true})); return true; })()`)
		p.srv.waitRequests(t, "GET /p/OTH/new/fields", n)
		p.until(`document.querySelector("#qc-body").value.indexOf("/attachments/") >= 0 && document.querySelector("#qc-body").getAttribute("data-attach-url").indexOf("/p/OTH/drafts/") === 0`)
		if got := eval[string](p, `document.querySelector('#vq-create-form input[name="draft"]').value`); got != draft {
			t.Fatalf("the draft changed on the switch: %q then %q", draft, got)
		}
		p.typeInto(`#qc-title`, "Across")
		p.click(`#vq-create-form button[type="submit"]`)
		p.until(createShut)
		p.goTo("/t/OTH-1")
		p.until(`!!document.querySelector('#ticket-desc img[src^="/attachments/"]')`)
		if att := eval[string](p, `document.querySelector("#attachments").textContent`); !strings.Contains(att, "quick.png") {
			t.Errorf("attachments: %q", att)
		}
		p.endChecks(w)
	})
}

// Both dialogs carry a Close button (VAQ-283): a tap on it closes the dialog
// as Escape does, and focus goes back to where it was.
func TestE2EDialogsHaveClose(t *testing.T) {
	env, _ := quickWorld(t)
	p := open(t, env, 375, 800)
	p.goTo("/p/WEB")
	for _, c := range []struct{ name, key, open, shut, button string }{
		{"quick create", "c", createOpen, createShut, `[data-create-close]`},
		{"palette", "/", paletteOpen, paletteShut, `[data-palette-close]`},
	} {
		p.key(c.key)
		p.until(c.open)
		if got := eval[string](p, `document.querySelector(`+js(c.button)+`).getAttribute("aria-label")`); got != "Close" {
			t.Fatalf("%s: label %q", c.name, got)
		}
		p.click(c.button)
		p.until(c.shut)
		p.until(`document.activeElement === document.body || !document.activeElement.closest("dialog")`)
	}
}

// Fewer fields hides the extra fields and keeps what was typed (VAQ-282):
// More again shows it, and Create sends it even while collapsed.
func TestE2EQuickCreateFewerKeepsText(t *testing.T) {
	env, _ := quickWorld(t)
	p := open(t, env, 1280, 800)
	p.goTo("/p/WEB")
	p.key("c")
	p.until(createOpen)
	p.click(`[data-create-more]`)
	p.until(`!!document.getElementById("qc-body")`)
	p.typeInto("#qc-body", "Keep me")
	p.click(`[data-create-more]`)
	p.until(`document.getElementById("vq-create-fields").hidden && document.querySelector("[data-create-more]").textContent.trim() === "More fields"`)
	p.click(`[data-create-more]`)
	p.until(`!document.getElementById("vq-create-fields").hidden`)
	if got := eval[string](p, `document.getElementById("qc-body").value`); got != "Keep me" {
		t.Fatalf("description %q after More again", got)
	}
	// Collapsed again, Create sends the description.
	p.click(`[data-create-more]`)
	p.until(`document.getElementById("vq-create-fields").hidden`)
	p.typeInto("#qc-title", "Has a body")
	p.key(enter)
	p.until(createShut)
	p.goTo("/t/WEB-4")
	p.until(`document.body.textContent.indexOf("Keep me") >= 0`)
}

// VAQ-322 (I2): a refusal on a field Fewer fields hid opens the box, so its
// message shows and takes focus.
func TestE2EQuickCreateFewerShowsRefusal(t *testing.T) {
	env, _ := quickWorld(t)
	p := open(t, env, 1280, 800)
	p.goTo("/p/WEB")
	p.key("c")
	p.until(createOpen)
	p.click(`[data-create-more]`)
	p.until(`!!document.getElementById("qc-parent")`)
	p.typeInto("#qc-parent", "OTH-99")
	p.click(`[data-create-more]`)
	p.until(`document.getElementById("vq-create-fields").hidden`)
	p.typeInto("#qc-title", "Bad parent")
	p.key(enter)
	p.until(`!document.getElementById("vq-create-fields").hidden && document.activeElement && document.activeElement.id === "qc-parent"`)
	if !eval[bool](p, `document.getElementById("qc-parent").getAttribute("aria-invalid") === "true"`) {
		t.Fatal("the parent isn't marked invalid")
	}
	if !eval[bool](p, createOpen) || eval[string](p, `document.querySelector("[data-create-more]").textContent.trim()`) != "Fewer fields" {
		t.Fatal("the dialog didn't stay open with its fields shown")
	}
}
