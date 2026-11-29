//go:build e2e

package e2e

import (
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-250, T2-R9: the toast lets clicks through to what it covers, and its
// close button takes them back.
func TestToastLetsClicksThrough(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				newProject(t, env, "TST")
				p := open(t, env, w, 700)
				p.scheme(scheme)
				p.goTo("/p/TST")
				// A control drawn where the toast lands (bottom centre).
				eval[bool](p, `(() => {
					const b = document.createElement("button");
					b.id = "under-toast"; b.type = "button"; b.textContent = "Under";
					b.style.cssText = "position:fixed;left:50%;bottom:20px;transform:translateX(-50%);z-index:10;padding:8px 24px";
					b.addEventListener("click", () => { window.vqUnder = (window.vqUnder || 0) + 1 });
					document.body.appendChild(b);
					window.vqToast("Something went wrong.");
					return true;
				})()`)
				p.until(`!!document.getElementById("vq-toast")`)
				if got := eval[string](p, `getComputedStyle(document.getElementById("vq-toast")).pointerEvents`); got != "none" {
					t.Fatalf("toast pointer-events %q", got)
				}
				if got := eval[string](p, `getComputedStyle(document.querySelector("#vq-toast [data-toast-close]")).pointerEvents`); got != "auto" {
					t.Fatalf("close pointer-events %q", got)
				}
				if !eval[bool](p, `(() => { const r = document.getElementById("under-toast").getBoundingClientRect(); return document.elementFromPoint(r.x + r.width/2, r.y + r.height/2).id === "under-toast" })()`) {
					t.Fatal("the toast covers the control")
				}
				p.click(`#under-toast`)
				p.until(`window.vqUnder === 1`)
				p.click(`#vq-toast [data-toast-close]`)
				p.until(`!document.getElementById("vq-toast")`)
			})
		}
	}
}
