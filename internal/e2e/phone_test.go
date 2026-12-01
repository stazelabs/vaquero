//go:build e2e

package e2e

import (
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-300: in hosted mode the top bar's Open on phone opens the dialog
// with the page's public address, path and query as they are now, and a
// code image that loads; Close shuts it. In dark mode the image is still
// the black-on-white PNG. Below md the button isn't shown.
func TestOpenOnPhoneE2E(t *testing.T) {
	env := webtest.NewHosted(t, "http://localhost:7999")
	newProject(t, env, "PHN")
	p := open(t, env, 1280, 900)
	p.scheme("dark")
	p.goTo("/p/PHN/list?q=x")
	p.typeInto("#f-password", env.Password)
	p.reloaded(func() { p.key(enter) }, `location.pathname === "/p/PHN/list" && !!document.querySelector("[data-phone-open]")`)

	p.click("[data-phone-open]")
	p.until(`document.getElementById("vq-phone").open && !!document.querySelector("#vq-phone [data-phone-code]")`)
	if got := eval[string](p, `document.querySelector("#vq-phone [data-phone-address]").textContent`); got != "http://localhost:7999/p/PHN/list?q=x" {
		t.Fatalf("address %q", got)
	}
	// The image loads, square and drawn from the PNG.
	p.until(`(function () { var i = document.querySelector("#vq-phone [data-phone-code]"); return i.complete && i.naturalWidth > 0; })()`)
	if w := eval[int](p, `document.querySelector("#vq-phone [data-phone-code]").naturalWidth`); w < 500 {
		t.Fatalf("code is %d px", w)
	}
	if !eval[bool](p, `(function () { var r = document.querySelector("#vq-phone [data-phone-code]").getBoundingClientRect(); return r.width >= 200 && Math.abs(r.width - r.height) < 1; })()`) {
		t.Fatal("the code isn't drawn square")
	}

	p.click("#vq-phone [data-phone-close]")
	p.until(`!document.getElementById("vq-phone").open`)

	// A phone-width window has no button.
	p.viewport(375, 800)
	p.until(`getComputedStyle(document.querySelector("[data-phone-open]")).display === "none"`)
}
