//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/chromedp/chromedp/kb"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

const (
	paletteOpen = `document.getElementById("vq-palette").open`
	paletteShut = `!document.getElementById("vq-palette").open`
	// paletteReady is true once rows for the text in the box are drawn.
	paletteRows = `document.querySelectorAll('#vq-palette-list [role="option"]').length > 0`
)

// paletteActive is the label of the row aria-activedescendant names.
func paletteActive(p *page) string {
	return eval[string](p, `(function () {
		var id = document.getElementById("vq-palette-input").getAttribute("aria-activedescendant");
		var el = id && document.getElementById(id);
		return el ? el.textContent.trim() : "";
	})()`)
}

// The command palette (VAQ-177, AB-R1, AB-R3): the keys, the rows, Enter,
// the field actions, quick create, Escape and focus.
func TestE2EPalette(t *testing.T) {
	t.Run("keys", func(t *testing.T) {
		env, _ := quickWorld(t)
		p := open(t, env, 1280, 800)
		p.goTo("/t/WEB-1")
		box := `#comments textarea[name="body"]`
		// Cmd+K works inside a comment box and types nothing there.
		p.do(focus(box))
		p.keyWith(kb.ModifierMeta, "k")
		p.until(paletteOpen)
		if v := eval[string](p, `document.querySelector(`+js(box)+`).value`); v != "" {
			t.Fatalf("Cmd+K typed %q", v)
		}
		p.key(escape)
		p.until(paletteShut + ` && document.activeElement.matches(` + js(box) + `)`)
		// A slash typed there is a slash.
		p.key("/")
		if eval[bool](p, paletteOpen) || eval[string](p, `document.querySelector(`+js(box)+`).value`) != "/" {
			t.Fatal("/ in a comment box opened the palette or wasn't typed")
		}
		// Elsewhere it opens it.
		p.goTo("/p/WEB")
		p.key("/")
		p.until(paletteOpen + ` && ` + paletteRows)
		// Esc closes and focus returns to where it was.
		p.key(escape)
		p.until(paletteShut)
	})

	t.Run("jump to a key and a page", func(t *testing.T) {
		env, _ := quickWorld(t)
		p := open(t, env, 1280, 800)
		p.goTo("/p/WEB")
		p.key("/")
		p.until(paletteOpen)
		p.key("WEB-2")
		p.reloaded(func() { p.key("\r") }, `location.pathname === "/t/WEB-2"`)

		p.goTo("/p/WEB")
		p.key("/")
		p.until(paletteOpen + ` && ` + paletteRows)
		for range 20 {
			if paletteActive(p) == "Inbox" || len(paletteActive(p)) >= 5 && paletteActive(p)[:5] == "Inbox" {
				break
			}
			p.key(kb.ArrowDown)
		}
		p.reloaded(func() { p.key("\r") }, `location.pathname === "/inbox"`)
	})

	t.Run("field actions on a ticket", func(t *testing.T) {
		env, _ := quickWorld(t)
		p := open(t, env, 1280, 800)
		p.goTo("/t/WEB-1")
		p.key("/")
		p.until(paletteOpen)
		p.typeInto("#vq-palette-input", "change stat")
		p.until(`document.querySelector('#vq-palette-list [data-palette-field="s"]') !== null`)
		p.key("\r")
		p.until(paletteShut + ` && document.querySelector('details[data-menu="field-status"]').open`)
	})

	t.Run("field actions on a selection", func(t *testing.T) {
		env, _ := bulkWorld(t, 3)
		p := open(t, env, 1280, 900)
		p.goTo("/p/VAQ/list")
		p.click(box("VAQ-1"))
		p.click(box("VAQ-2"))
		p.key("/")
		p.until(paletteOpen + ` && ` + paletteRows)
		p.typeInto("#vq-palette-input", "assign")
		p.until(`document.querySelector('#vq-palette-list').textContent.indexOf("Assign 2 tickets…") >= 0`)
		p.key("\r")
		p.until(paletteShut + ` && document.querySelector('#vq-bulk details[data-menu="bulk-assignee"]').open`)
		// The selection is still there.
		if got := selectedKeys(p); got != "VAQ-1,VAQ-2" {
			t.Fatalf("selected %q", got)
		}
	})

	t.Run("new ticket and save view", func(t *testing.T) {
		env, _ := quickWorld(t)
		p := open(t, env, 1280, 800)
		p.goTo("/p/WEB/list")
		p.key("/")
		p.until(paletteOpen)
		p.typeInto("#vq-palette-input", "new tick")
		p.until(`document.querySelector('#vq-palette-list [data-palette-create]') !== null`)
		p.key("\r")
		p.until(paletteShut + ` && ` + createOpen)
		p.key(escape)
		p.until(createShut)
		p.key("/")
		p.until(paletteOpen)
		p.typeInto("#vq-palette-input", "save v")
		p.until(`document.querySelector('#vq-palette-list [data-palette-save-view]') !== null`)
		p.key("\r")
		p.until(paletteShut + ` && document.querySelector('details[data-menu="save-view"]').open && document.activeElement.id === "f-view-name"`)
	})

	t.Run("the sidebar box opens it with its text", func(t *testing.T) {
		env, _ := quickWorld(t)
		p := open(t, env, 1280, 800)
		p.goTo("/p/WEB")
		p.click(`#vq-search`)
		p.until(paletteOpen + ` && document.activeElement.id === "vq-palette-input"`)
		p.key(escape)
		// Focus came back to the box without opening it again.
		p.until(paletteShut + ` && document.activeElement.id === "vq-search"`)
		if eval[bool](p, paletteOpen) {
			t.Fatal("the palette opened again on returning focus")
		}
	})

	t.Run("a refresh waits while it is open", func(t *testing.T) {
		env, f := quickWorld(t)
		p := open(t, env, 1280, 800)
		p.goTo("/p/WEB/list")
		p.key("/")
		p.until(paletteOpen)
		f.ticket("Late card", "Todo")
		p.until(`document.querySelector("#list[data-vq-deferred]") !== null`)
		p.key(escape)
		p.until(`document.querySelector("#list").textContent.indexOf("Late card") >= 0`)
	})
}

func TestE2EPaletteSidebarBoxBelowMd(t *testing.T) {
	env, _ := quickWorld(t)
	p := open(t, env, 375, 800)
	p.goTo("/p/WEB")
	p.click(`[aria-label="Menu"], [data-menu-button]`)
	p.until(`document.querySelector("#vq-sidebar[data-open]") !== null`)
	p.click(`#vq-search`)
	p.until(paletteOpen)
}

func TestE2EPaletteLayout(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env, _ := quickWorld(t)
				p := open(t, env, w, 800)
				p.scheme(scheme)
				p.goTo("/p/WEB")
				p.key("/")
				p.until(paletteOpen + ` && ` + paletteRows)
				r := p.rect(`#vq-palette`)
				if r.Left < 0 || r.Right > float64(w) || r.Top < 0 || r.Bottom > 800 {
					t.Errorf("the palette spans %.0f-%.0f by %.0f-%.0f at %d px", r.Left, r.Right, r.Top, r.Bottom, w)
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the page is %d px wide at %d px", sw, w)
				}
			})
		}
	}
}

// The review's fixes to the palette (VAQ-177): the sidebar box says it
// opens a dialog, a menu left open behind it doesn't take the first
// Escape, a failed load never runs a row later unprompted, and New ticket
// with no project goes to the new-project form, as c does.
func TestE2EPaletteEdges(t *testing.T) {
	t.Run("the sidebar box opens a dialog", func(t *testing.T) {
		env, _ := quickWorld(t)
		p := open(t, env, 1280, 800)
		p.goTo("/p/WEB")
		p.until(`document.getElementById("vq-search").getAttribute("aria-haspopup") === "dialog"`)
	})

	t.Run("an open menu behind it", func(t *testing.T) {
		env, _ := quickWorld(t)
		p := open(t, env, 1280, 800)
		p.goTo("/p/WEB/list")
		p.click(`details[data-menu="priority"] > summary`)
		p.until(`document.querySelector('details[data-menu="priority"]').open`)
		p.keyWith(kb.ModifierMeta, "k")
		p.until(paletteOpen)
		p.key(escape)
		p.until(paletteShut)
	})

	t.Run("a failed load runs nothing later", func(t *testing.T) {
		env, _ := quickWorld(t)
		rec := record(t, env)
		p := open(t, env, 1280, 800)
		p.goTo("/p/WEB")
		// Count settled palette fetches, so the test knows the failure has
		// been handled before Enter.
		eval[bool](p, `(function () {
			window.__pf = 0;
			var f = window.fetch;
			window.fetch = function (u) {
				var r = f.apply(this, arguments);
				if (String(u).indexOf("/palette") === 0) { r.then(function () {}, function () {}).then(function () { window.__pf++; }); }
				return r;
			};
			return true;
		})()`)
		rec.failWhen(func(r *http.Request) bool { return r.URL.Path == "/palette" })
		p.key("/")
		p.until(paletteOpen + ` && window.__pf > 0`)
		p.until(`true`) // the failed answer's handlers have run
		p.key("\r")
		rec.failWhen(nil)
		p.key("inbox")
		p.until(`location.pathname !== "/p/WEB" || (window.__pf > 1 && ` + paletteRows + `)`)
		if path := eval[string](p, `location.pathname`); path != "/p/WEB" || !eval[bool](p, paletteOpen) {
			t.Fatalf("a row ran unprompted: at %s", path)
		}
	})

	t.Run("new ticket with no project", func(t *testing.T) {
		env := webtest.New(t)
		p := open(t, env, 1280, 800)
		p.goTo("/")
		p.key("/")
		p.until(paletteOpen)
		p.typeInto("#vq-palette-input", "new tick")
		p.until(`document.querySelector('#vq-palette-list [data-palette-create]') !== null`)
		p.reloaded(func() { p.key("\r") }, `location.pathname === "/projects/new"`)
	})
}
