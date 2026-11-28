//go:build e2e

package e2e

import (
	"fmt"
	"testing"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// clipboard grants or denies the page's clipboard (read and write).
func (p *page) clipboard(setting browser.PermissionSetting) {
	p.t.Helper()
	id := chromedp.FromContext(p.ctx).BrowserContextID
	for _, name := range []string{"clipboard-read", "clipboard-write"} {
		if _, err := chromedp.Call(p.ctx, browser.SetPermission, browser.SetPermissionParams{
			Permission: &browser.PermissionDescriptor{Name: name}, Setting: setting,
			Origin: p.env.Server.URL, BrowserContextID: id,
		}); err != nil {
			p.t.Fatalf("set %s %s: %v", name, setting, err)
		}
	}
}

// readClipboard is the clipboard's text.
func (p *page) readClipboard() string {
	p.t.Helper()
	v, err := chromedp.Run(p.ctx, chromedp.Evaluate[string](`navigator.clipboard.readText()`, chromedp.EvalAwaitPromise))
	if err != nil {
		p.t.Fatalf("read the clipboard: %v", err)
	}
	return v
}

// writeClipboard puts text on the clipboard.
func (p *page) writeClipboard(text string) {
	p.t.Helper()
	if _, err := chromedp.Run(p.ctx, chromedp.Evaluate[bool](`navigator.clipboard.writeText(`+js(text)+`).then(function () { return true; })`, chromedp.EvalAwaitPromise)); err != nil {
		p.t.Fatalf("write the clipboard: %v", err)
	}
}

const copiedToast = `!!document.getElementById("vq-toast") && document.getElementById("vq-toast").textContent.indexOf("Copied.") >= 0`

// TestE2EWorkThisCopy: Work this's Copy puts the exact line on the
// clipboard and says "Copied."; refused, it selects the line and shows no
// error. y on the ticket page copies, and y typed in a field is a y.
// Focus's Next rows reveal the line on keyboard focus.
func TestE2EWorkThisCopy(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "WEB")
	f.ticket("Ready one", "")
	const line = "Claim WEB-1 with claim_ticket and work it."
	const row = `[data-work-this-page] [data-work-this]`
	for _, width := range []int64{640, 1280} {
		for _, sc := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", width, sc), func(t *testing.T) {
				p := open(t, env, width, 900)
				p.scheme(sc)
				p.clipboard(browser.PermissionSettingGranted)
				p.goTo("/t/WEB-1")
				if got := eval[string](p, `document.querySelector(`+js(row+" [data-work-line]")+`).textContent`); got != line {
					t.Fatalf("the line reads %q", got)
				}
				if eval[bool](p, `document.documentElement.scrollWidth > window.innerWidth`) {
					t.Error("the page scrolls sideways")
				}
				p.writeClipboard("before")
				p.click(row + " [data-copy]")
				p.until(copiedToast)
				if got := p.readClipboard(); got != line {
					t.Fatalf("Copy put %q on the clipboard", got)
				}

				// y copies the line.
				eval[bool](p, `(document.getElementById("vq-toast").remove(), true)`)
				p.writeClipboard("before")
				eval[bool](p, `(document.activeElement && document.activeElement.blur(), true)`)
				p.key("y")
				p.until(copiedToast)
				if got := p.readClipboard(); got != line {
					t.Fatalf("y put %q on the clipboard", got)
				}

				// y typed in the comment box is a y.
				eval[bool](p, `(document.getElementById("vq-toast").remove(), true)`)
				p.writeClipboard("before")
				p.typeInto(`textarea[name="body"]`, "y")
				if v := eval[string](p, `document.querySelector('textarea[name="body"]').value`); v != "y" {
					t.Fatalf("the comment box holds %q", v)
				}
				if eval[bool](p, `!!document.getElementById("vq-toast")`) || p.readClipboard() != "before" {
					t.Fatal("y in the comment box copied the line")
				}

				// Focus: the Next row's line shows once the row's link has
				// keyboard focus, and its copy button copies it.
				p.goTo("/p/WEB")
				const reveal = `li[data-card="WEB-1"] [data-work-this]`
				if eval[bool](p, `getComputedStyle(document.querySelector(`+js(reveal)+`)).display !== "none"`) {
					t.Fatal("the Next row shows its line before hover or focus")
				}
				p.do(focus(`li[data-card="WEB-1"] > a`))
				p.until(`getComputedStyle(document.querySelector(` + js(reveal) + `)).display !== "none"`)
				p.writeClipboard("before")
				p.click(reveal + " [data-copy]")
				p.until(copiedToast)
				if got := p.readClipboard(); got != line {
					t.Fatalf("the Next row's copy put %q on the clipboard", got)
				}
				if eval[string](p, `location.pathname`) != "/p/WEB" {
					t.Fatal("the copy button opened the ticket")
				}
			})
		}
	}

	// Refused: Copy selects the line instead, with no error toast.
	t.Run("refused", func(t *testing.T) {
		p := open(t, env, 1280, 900)
		p.clipboard(browser.PermissionSettingDenied)
		p.goTo("/t/WEB-1")
		p.click(row + " [data-copy]")
		p.until(`String(window.getSelection()) === ` + js(line))
		if eval[bool](p, `!!document.getElementById("vq-toast")`) {
			t.Fatalf("a toast showed: %s", eval[string](p, `document.getElementById("vq-toast").textContent`))
		}
	})

	// No clipboard at all: the same.
	t.Run("missing", func(t *testing.T) {
		p := open(t, env, 1280, 900)
		p.goTo("/t/WEB-1")
		eval[bool](p, `(Object.defineProperty(navigator, "clipboard", {value: undefined, configurable: true}), true)`)
		p.key("y")
		p.until(`String(window.getSelection()) === ` + js(line))
		if eval[bool](p, `!!document.getElementById("vq-toast")`) {
			t.Fatal("a toast showed with no clipboard")
		}
	})
}
