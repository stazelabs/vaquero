//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

const titleBox = `[data-title-form] input[name="title"]`

func titleOpen(p *page, text string) {
	p.click(`[data-title]`)
	p.until(`document.activeElement && document.activeElement.matches('` + titleBox + `')`)
	eval[bool](p, `(document.activeElement.value = `+js(text)+`, true)`)
}

func (f *fixture) retitle(id, title string) {
	f.t.Helper()
	if _, err := f.env.Deps.Core.PatchTicket(context.Background(), f.env.Deps.Actor.ID, id, core.TicketPatch{Title: &title}, 0); err != nil {
		f.t.Fatal(err)
	}
}

// VAQ-253: a chip saved with the title box open and edited keeps the
// draft; Enter then saves it, and nothing is stale.
func TestTitleDraftSurvivesChipSave(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TTL")
	tk := f.ticket("Original", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/TTL-1")
	titleOpen(p, "My draft")
	p.openDetails(`details[data-menu="field-priority"]`)
	p.click(`details[data-menu="field-priority"] button[value="3"]`)
	p.until(chip("priority") + ` === "Medium"`)
	p.until(`!document.querySelector("[data-title-form]").hidden && document.querySelector('` + titleBox + `').value === "My draft"`)
	p.click(titleBox)
	p.key(enter)
	p.until(`!document.querySelector("[data-title]").hidden && document.querySelector("[data-title]").textContent === "My draft"`)
	if got := f.now(tk.ID); got.Title != "My draft" || got.Priority != 3 {
		t.Fatalf("title %q priority %d", got.Title, got.Priority)
	}
	if eval[bool](p, `!!document.getElementById("vq-toast")`) {
		t.Error("a toast showed: the save was stale")
	}
}

// A title save refused as stale keeps the box open on the typed text, with
// the title now under it; the ticket is unchanged until the second Enter.
func TestTitleDraftOnStaleSave(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TTS")
	tk := f.ticket("Original", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/TTS-1")
	titleOpen(p, "My draft")
	f.retitle(tk.ID, "Theirs")
	p.key(enter)
	p.until(toastSays("This ticket changed since you opened it."))
	p.until(`!document.querySelector("[data-title-form]").hidden && document.querySelector('` + titleBox + `').value === "My draft" && document.querySelector("[data-title-current]") && document.querySelector("[data-title-current]").textContent.indexOf("Theirs") >= 0`)
	if got := f.now(tk.ID); got.Title != "Theirs" {
		t.Fatalf("title %q", got.Title)
	}
	p.key(enter)
	p.until(`!document.querySelector("[data-title]").hidden && document.querySelector("[data-title]").textContent === "My draft"`)
	if got := f.now(tk.ID); got.Title != "My draft" {
		t.Fatalf("title %q", got.Title)
	}
}

// A change from elsewhere with the box open: a chip saved afterwards is
// refused as stale and swaps the head, the box comes back open with the
// draft, and saving the draft is refused as stale too (it keeps its old
// version: the head didn't name it as the one it was saved from).
func TestTitleDraftAfterForeignChange(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TTF")
	tk := f.ticket("Original", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/TTF-1")
	titleOpen(p, "My draft")
	prio := int64(2)
	if _, err := env.Deps.Core.PatchTicket(context.Background(), env.Deps.Actor.ID, tk.ID, core.TicketPatch{Priority: &prio}, 0); err != nil {
		t.Fatal(err)
	}
	p.openDetails(`details[data-menu="field-priority"]`)
	p.click(`details[data-menu="field-priority"] button[value="3"]`)
	p.until(toastSays("This ticket changed since you opened it."))
	p.until(chip("priority") + ` === "High"`)
	p.until(`!document.querySelector("[data-title-form]").hidden && document.querySelector('` + titleBox + `').value === "My draft"`)
	eval[bool](p, `(document.getElementById("vq-toast").remove(), true)`)
	p.click(titleBox)
	p.key(enter)
	p.until(toastSays("This ticket changed since you opened it."))
	p.until(`!document.querySelector("[data-title-form]").hidden && document.querySelector('` + titleBox + `').value === "My draft"`)
	if got := f.now(tk.ID); got.Title != "Original" {
		t.Fatalf("title %q", got.Title)
	}
}

// A title save that fails (a 500) leaves nothing behind: a later swap of the
// head that isn't the page's own still keeps the draft.
func TestTitleDraftAfterFailedSave(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TTR")
	f.ticket("Original", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/TTR-1")
	titleOpen(p, "My draft")
	p.srv.failWhen(func(r *http.Request) bool {
		return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/fields")
	})
	eval[bool](p, `(document.body.addEventListener("htmx:afterRequest", function () { window.vqRequestDone = true; }), true)`)
	p.key(enter)
	p.until(`window.vqRequestDone === true`)
	p.srv.failWhen(nil)
	eval[bool](p, `(document.querySelector("[data-title-form]").dataset.old = "1", htmx.ajax("GET", "/t/TTR-1", { target: "#ticket-head", select: "#ticket-head", swap: "outerHTML" }), true)`)
	p.until(`!document.querySelector("[data-title-form][data-old]")`)
	p.until(`!document.querySelector("[data-title-form]").hidden && document.querySelector('` + titleBox + `').value === "My draft"`)
}

// A draft kept by a stale save is still a draft (VAQ-253): a chip saved
// afterwards carries it through the head's swap with the current title
// still named under it, a live refresh once focus has left the box waits
// for it, and Enter then saves it.
func TestTitleDraftAfterStaleSaveStaysADraft(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TSD")
	tk := f.ticket("Original", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/TSD-1")
	titleOpen(p, "My draft")
	f.retitle(tk.ID, "Theirs")
	p.key(enter)
	p.until(toastSays("This ticket changed since you opened it."))
	drafted := `!document.querySelector("[data-title-form]").hidden && document.querySelector('` + titleBox + `').value === "My draft"`
	current := `!!document.querySelector("[data-title-current]") && document.querySelector("[data-title-current]").textContent.indexOf("Theirs") >= 0`
	p.until(drafted + " && " + current)

	p.openDetails(`details[data-menu="field-priority"]`)
	p.click(`details[data-menu="field-priority"] button[value="3"]`)
	p.until(chip("priority") + ` === "Medium"`)
	p.until(drafted + " && " + current)

	eval[bool](p, `(document.activeElement && document.activeElement.blur(), true)`)
	f.ticket("Elsewhere", "Todo")
	p.until(`document.getElementById("ticket-head").hasAttribute("data-vq-deferred") || document.querySelector("[data-title-form]").hidden`)
	if !eval[bool](p, drafted) {
		t.Fatal("a live refresh closed the draft")
	}

	p.click(titleBox)
	p.key(enter)
	p.until(`!document.querySelector("[data-title]").hidden && document.querySelector("[data-title]").textContent === "My draft"`)
	if got := f.now(tk.ID); got.Title != "My draft" || got.Priority != 3 {
		t.Fatalf("title %q priority %d", got.Title, got.Priority)
	}
}

// Escape after a stale save puts back the title now, not the draft, and the
// box opens again on that title with no "Current title" line.
func TestTitleEscapeAfterStaleSave(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "TSE")
	tk := f.ticket("Original", "Todo")
	p := open(t, env, 1280, 900)
	p.goTo("/t/TSE-1")
	titleOpen(p, "My draft")
	f.retitle(tk.ID, "Theirs")
	p.key(enter)
	p.until(`!!document.querySelector("[data-title-current]") && !document.querySelector("[data-title-form]").hidden && document.querySelector('` + titleBox + `').value === "My draft" && document.activeElement.matches('` + titleBox + `')`)
	p.key(escape)
	p.until(`!document.querySelector("[data-title]").hidden && document.querySelector("[data-title]").textContent === "Theirs"`)
	p.click(`[data-title]`)
	p.until(`document.activeElement && document.activeElement.matches('` + titleBox + `')`)
	if got := eval[string](p, `document.querySelector('`+titleBox+`').value`); got != "Theirs" {
		t.Fatalf("the box opened on %q", got)
	}
	if eval[bool](p, `!!document.querySelector("[data-title-current]") && !document.querySelector("[data-title-current]").closest("[hidden]")`) {
		t.Error("the Current title line still shows")
	}
}
