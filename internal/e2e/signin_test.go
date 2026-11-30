//go:build e2e

package e2e

import (
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-267: hosted mode's sign-in in a real browser, at phone and desktop
// widths: a page asks for the password, Enter signs in and lands where it
// was going, and Sign out (in the sidebar's foot, the drawer below md)
// comes back to the sign-in page with its toast. No CSP refusals.
func TestSignInE2E(t *testing.T) {
	for _, w := range []int64{375, 1280} {
		t.Run(map[int64]string{375: "phone", 1280: "desktop"}[w], func(t *testing.T) {
			env := webtest.NewHosted(t, "http://localhost:7999")
			p := open(t, env, w, 900)
			p.goTo("/my")
			if got := p.path(); got != "/signin?next=%2Fmy" {
				t.Fatalf("signed out, /my is %s", got)
			}
			if !eval[bool](p, visible(`#f-password`)) || eval[bool](p, `!!document.getElementById("vq-sidebar")`) {
				t.Fatal("the sign-in page isn't one password field without the sidebar")
			}
			p.typeInto("#f-password", env.Password)
			p.reloaded(func() { p.key(enter) }, `location.pathname === "/my" && !!document.getElementById("vq-sidebar")`)
			if w < 768 {
				p.click("[data-menu-button]")
			}
			p.reloaded(func() { p.click(`[data-signout] button`) },
				`location.pathname === "/signin" && !!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf("Signed out.") >= 0`)
			p.goTo("/")
			if got := p.path(); got != "/signin" {
				t.Fatalf("after sign out, / is %s", got)
			}
		})
	}
}
