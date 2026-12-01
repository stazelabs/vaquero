//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// inView is true when the first error message in main sits inside the
// viewport and the focused element is the field it describes.
const inView = `(function () {
	var m = document.querySelector('main [role="alert"]');
	if (!m) { return false; }
	var r = m.getBoundingClientRect();
	var a = document.activeElement;
	return r.top >= 0 && r.bottom <= window.innerHeight && !!a &&
		a.getAttribute("aria-invalid") === "true";
})()`

// VAQ-209: a refused settings form re-renders with 422 and its message is
// in view, its field focused, however low on the page the form is.
func TestRefusedSettingsFormInView(t *testing.T) {
	t.Run("link loop", func(t *testing.T) {
		env := webtest.New(t)
		a := newProject(t, env, "AAA")
		newProject(t, env, "BBB")
		if _, err := env.Deps.Core.AddProjectLink(context.Background(), env.Deps.Actor.ID, a.project.ID, "depends on", "BBB"); err != nil {
			t.Fatal(err)
		}
		p := open(t, env, 1280, 700)
		p.goTo("/p/BBB/settings/links")
		eval[bool](p, `(document.getElementById("f-project").value = "AAA") === "AAA"`)
		p.reloaded(func() { p.click(`form[action="/p/BBB/links"] button[type=submit]`) }, `!!document.querySelector('main [role="alert"]')`)
		p.until(inView)
	})
	t.Run("fetch minutes 3", func(t *testing.T) {
		r := gittest.Repo(t)
		r.WriteCommit("a.md", "a", "first")
		env := webtest.New(t)
		newProject(t, env, "REP")
		p := open(t, env, 1280, 700)
		p.goTo("/p/REP/settings/repository")
		p.typeInto("#f-repo-path", r.Dir)
		eval[bool](p, `(document.getElementById("f-fetch-minutes").value = "3") === "3"`)
		p.reloaded(func() { p.click("#repository button[type=submit]") }, `!!document.querySelector('main [role="alert"]')`)
		p.until(inView)
	})
	t.Run("no error never scrolls", func(t *testing.T) {
		env := webtest.New(t)
		newProject(t, env, "QUI")
		p := open(t, env, 1280, 700)
		p.goTo("/p/QUI/settings")
		if y := eval[float64](p, `window.scrollY`); y != 0 {
			t.Fatalf("scrolled to %v", y)
		}
	})
}

// AA-R12, AA-R15: the side list stacks above the page at 375 px and sits
// beside it at 1280 px, light and dark; an old #anchor lands on its page;
// the key change and the delete ask in the one dialog, and Cancel changes
// nothing.
func TestE2ESettings(t *testing.T) {
	const navBox = `(function () {
		var n = document.querySelector("[data-settings-nav]");
		var c = n.nextElementSibling;
		var a = n.getBoundingClientRect(), b = c.getBoundingClientRect();
		return {Left: a.left, Top: a.top, Right: a.right, Bottom: a.bottom, Width: b.left, Height: b.top};
	})()`
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("layout-%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				newProject(t, env, "SET")
				p := open(t, env, w, 900)
				p.scheme(scheme)
				for _, path := range []string{"/p/SET/settings", "/p/SET/settings/statuses", "/p/SET/settings/archive"} {
					p.goTo(path)
					box := eval[rect](p, navBox)
					if w < 768 {
						// Stacked: the page starts below the list.
						if box.Height < box.Bottom-1 {
							t.Fatalf("%s: the page (top %.0f) starts above the list's end (%.0f)", path, box.Height, box.Bottom)
						}
					} else if box.Width < box.Right-1 || box.Height > box.Bottom {
						// Beside: the page starts to the right of the list.
						t.Fatalf("%s: the page (left %.0f) is not beside the list (right %.0f)", path, box.Width, box.Right)
					}
					if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
						t.Fatalf("%s is %d px wide at %d px", path, sw, w)
					}
					if !eval[bool](p, `document.querySelectorAll('[data-settings-nav] [aria-current="page"]').length === 1`) {
						t.Fatalf("%s: the list marks no single current page", path)
					}
				}
			})
		}
	}

	t.Run("old anchors", func(t *testing.T) {
		env := webtest.New(t)
		newProject(t, env, "SET")
		p := open(t, env, 1280, 900)
		for anchor, page := range map[string]string{"repository": "/p/SET/settings/repository", "workflow": "/p/SET/settings/workflow", "tags": "/p/SET/settings/tags", "links": "/p/SET/settings/links"} {
			// The page replaces itself on load: wait for the new address.
			p.do(chromedp.Navigate(p.env.Server.URL + "/p/SET/settings#" + anchor))
			cond := `location.pathname === ` + js(page) + ` && document.readyState === "complete" && typeof window.vqToast === "function"`
			var err error
			for range 10 { // the old page's context ends under the poll
				if _, err = chromedp.Run(p.ctx, chromedp.Poll[bool](cond, chromedp.WithPollingTimeout(wait))); err == nil {
					break
				}
			}
			if err != nil {
				t.Fatalf("#%s: %v", anchor, err)
			}
		}
		// An anchor that stays on General doesn't move.
		p.goTo("/p/SET/settings#icon")
		if path := eval[string](p, `location.pathname`); path != "/p/SET/settings" {
			t.Fatalf("#icon moved to %s", path)
		}
	})

	t.Run("key and delete ask", func(t *testing.T) {
		env := webtest.New(t)
		f := newProject(t, env, "SET")
		p := open(t, env, 1280, 900)
		p.goTo("/p/SET/settings")
		before := f.events()
		p.typeInto("#f-new-key", "NEWK")
		p.click(`form[action="/p/SET/key"] button[type="submit"]`)
		p.until(`document.getElementById("vq-confirm").open`)
		if msg := eval[string](p, `document.querySelector("[data-confirm-message]").textContent`); !strings.Contains(msg, "Change the key of SET? Ticket links, branch names and commit messages that use SET stop working.") {
			t.Fatalf("asks %q", msg)
		}
		p.click("[data-confirm-cancel]")
		p.until(`!document.getElementById("vq-confirm").open`)
		if f.events() != before || eval[string](p, `location.pathname`) != "/p/SET/settings" {
			t.Fatal("Cancel changed something")
		}

		p.goTo("/p/SET/settings/archive")
		p.typeInto(`form[action="/p/SET/delete"] input[name="confirm"]`, "SET")
		p.click(`form[action="/p/SET/delete"] button[type="submit"]`)
		p.until(`document.getElementById("vq-confirm").open`)
		if msg := eval[string](p, `document.querySelector("[data-confirm-message]").textContent`); !strings.Contains(msg, "Delete SET and everything in it? A backup of the database is saved first.") {
			t.Fatalf("asks %q", msg)
		}
		p.click("[data-confirm-cancel]")
		p.until(`!document.getElementById("vq-confirm").open`)
		if f.events() != before {
			t.Fatal("Cancel deleted something")
		}
	})
}

// AA-R14, AA-R16: the tier map form saves a harness added in its blank row,
// removing one asks first, and neither the form nor the overview's settings
// table makes the page scroll sideways, at 375 px and wider, light and dark.
func TestE2ETierMapAndOverview(t *testing.T) {
	const save = `form[action="/p/TIE/workflow"] button:not([name]):not(.sr-only)`
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "TIE")
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/p/TIE/settings/workflow")
				p.typeInto("#f-tm-2-harness", "gemini")
				p.typeInto("#f-tm-2-standard", "gem-std")
				p.reloaded(func() { p.click(save) }, `document.getElementById("f-tm-2-harness") && document.getElementById("f-tm-2-harness").value === "gemini"`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the form is %d px wide at %d px", sw, w)
				}
				got, err := env.Deps.R.GetProject(context.Background(), f.project.ID)
				if err != nil || !strings.Contains(got.TierMap, `"gemini":{"standard":"gem-std"}`) {
					t.Fatalf("%v %q", err, got.TierMap)
				}

				// Remove asks; Cancel keeps the row.
				p.click(`button[name="remove"][value="2"]`)
				p.until(`document.getElementById("vq-confirm").open`)
				if msg := eval[string](p, `document.querySelector("[data-confirm-message]").textContent`); msg != "Remove gemini from the tier map?" {
					t.Fatalf("asks %q", msg)
				}
				p.click("[data-confirm-cancel]")
				p.until(`!document.getElementById("vq-confirm").open`)
				if got, _ := env.Deps.R.GetProject(context.Background(), f.project.ID); !strings.Contains(got.TierMap, "gemini") {
					t.Fatal("Cancel removed the row")
				}
				p.reloaded(func() {
					p.click(`button[name="remove"][value="2"]`)
					p.until(`document.getElementById("vq-confirm").open`)
					p.click("[data-confirm-ok]")
				}, `document.getElementById("f-tm-2-harness") && document.getElementById("f-tm-2-harness").value === ""`)
				if got, _ := env.Deps.R.GetProject(context.Background(), f.project.ID); got.TierMap != "" {
					t.Fatalf("%q", got.TierMap)
				}

				p.goTo("/admin")
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Fatalf("the overview is %d px wide at %d px", sw, w)
				}
				if n := eval[int64](p, `document.querySelectorAll("#settings tbody tr").length`); n != 14 {
					t.Fatalf("the settings table has %d rows, not the data directory and 13 settings", n)
				}
			})
		}
	}
}

// Deleting a project from its settings lands on the projects page with its
// own toast (VAQ-281). The delete's event triggers a live refresh of a part
// showing the gone project, which answers with a reload; a stand-in live
// part, refreshed over and over around the delete, must never reload the
// page over the delete's redirect or change its toast.
func TestE2EProjectDeleteIgnoresLiveRefresh(t *testing.T) {
	env := webtest.New(t)
	newProject(t, env, "SET")
	p := open(t, env, 1280, 900)
	p.goTo("/p/SET/settings/archive")
	eval[bool](p, `(function () {
		var d = document.createElement("div");
		d.id = "vq-test-live";
		d.setAttribute("data-live", "");
		d.setAttribute("hx-get", "/p/SET/board");
		d.setAttribute("hx-trigger", "vq:change");
		d.setAttribute("hx-swap", "none");
		document.body.appendChild(d);
		window.htmx.process(d);
		window.__same = true;
		setInterval(function () { window.htmx.trigger(d, "vq:change"); }, 4);
		return true;
	})()`)
	p.typeInto(`form[action="/p/SET/delete"] input[name="confirm"]`, "SET")
	p.click(`form[action="/p/SET/delete"] button[type="submit"]`)
	p.until(`document.getElementById("vq-confirm").open`)
	p.reloaded(func() { p.click(`[data-confirm-ok]`) }, `location.pathname === "/"`)
	p.until(`!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf("Project SET deleted.") >= 0`)
}

// Closing a dialog through its method="dialog" form never navigates, so it
// doesn't hold back live refreshes the way a real post does (VAQ-322).
func TestE2EDialogCloseKeepsLiveRefresh(t *testing.T) {
	env := webtest.New(t)
	newProject(t, env, "SET")
	p := open(t, env, 1280, 900)
	p.goTo("/p/SET/settings/archive")
	eval[bool](p, `(function () {
		var d = document.createElement("div");
		d.id = "vq-test-live";
		d.setAttribute("data-live", "");
		d.setAttribute("hx-get", "/p/SET/board");
		d.setAttribute("hx-trigger", "vq:change");
		d.setAttribute("hx-swap", "none");
		document.body.appendChild(d);
		window.htmx.process(d);
		window.__refreshed = 0;
		d.addEventListener("htmx:afterRequest", function () { window.__refreshed++; });
		return true;
	})()`)
	p.key("?")
	p.until(`document.getElementById("vq-shortcuts").open`)
	p.click(`#vq-shortcuts form[method="dialog"] button[type="submit"]`)
	p.until(`!document.getElementById("vq-shortcuts").open`)
	eval[bool](p, `(window.htmx.trigger(document.getElementById("vq-test-live"), "vq:change"), true)`)
	p.until(`window.__refreshed > 0`)
}
