//go:build e2e

package e2e

import (
	"context"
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

// TestSignInExpiredRedirects (VAQ-267): a page left open after its sign-in
// ended (here every browser signed out from the server) doesn't fail
// silently: the next htmx action, a status change in the field bar, sends
// the browser to the sign-in page with the ticket as next.
func TestSignInExpiredRedirects(t *testing.T) {
	env := webtest.NewHosted(t, "http://localhost:7999")
	f := newProject(t, env, "OUT")
	tk := f.ticket("Left open", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/OUT-1")
	p.typeInto("#f-password", env.Password)
	p.reloaded(func() { p.key(enter) }, `location.pathname === "/t/OUT-1" && !!document.querySelector('details[data-menu="field-status"]')`)

	if err := env.Deps.Core.EndSignIns(context.Background(), env.Deps.Actor.ID); err != nil {
		t.Fatal(err)
	}
	p.openDetails(`details[data-menu="field-status"]`)
	p.reloaded(func() {
		p.click(`details[data-menu="field-status"] button[value="` + f.status["In progress"].ID + `"]`)
	}, `location.pathname === "/signin" && !!document.getElementById("f-password")`)
	if got := p.path(); got != "/signin?next=%2Ft%2FOUT-1" {
		t.Fatalf("after the sign-in ended, the page went to %s", got)
	}
	if got := f.now(tk.ID); got.StatusID != f.status["Todo"].ID {
		t.Fatalf("a signed-out save changed the status to %s", got.StatusID)
	}
}
