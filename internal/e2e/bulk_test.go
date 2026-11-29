//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// box is the select box of a list row.
func box(key string) string { return `input[data-select][aria-label="Select ` + key + `"]` }

// selectedKeys are the keys of the checked boxes, in row order.
func selectedKeys(p *page) string {
	return eval[string](p, `Array.from(document.querySelectorAll("input[data-select]:checked")).map(function (b) { return b.value.split("@")[0]; }).join(",")`)
}

// clickShift clicks the element sel matches with Shift held.
func (p *page) clickShift(sel string) {
	p.t.Helper()
	r := p.rect(sel)
	p.do(chromedp.MouseClickXY(r.cx(), r.Top+r.Height/2, chromedp.ButtonModifiers(chromedp.ModifierShift)))
}

func bulkWorld(t *testing.T, n int) (*webtest.Env, *fixture) {
	t.Helper()
	env := webtest.New(t)
	f := newProject(t, env, "VAQ")
	for i := 1; i <= n; i++ {
		f.ticket(fmt.Sprintf("Row %d", i), "Todo")
	}
	return env, f
}

// Bulk select in the list (VAQ-179, AB-R1, AB-R13): boxes, Shift+click, x,
// Esc, the bar's menus and keys, a live refresh that keeps the selection,
// and a stale row that fails alone and stays selected.
func TestE2EBulkSelect(t *testing.T) {
	env, f := bulkWorld(t, 6)
	p := open(t, env, 1280, 900)
	rec := p.srv
	p.goTo("/p/VAQ/list")
	count := func() string { return eval[string](p, `document.querySelector("[data-bulk-count]").textContent`) }
	barShown := func() bool { return eval[bool](p, `!document.getElementById("vq-bulk").hidden`) }
	if barShown() {
		t.Fatal("the bar shows with nothing selected")
	}

	// Two boxes, then Shift+click two rows down: VAQ-2 to VAQ-4 join.
	p.click(box("VAQ-1"))
	p.click(box("VAQ-2"))
	p.clickShift(box("VAQ-4"))
	if got := selectedKeys(p); got != "VAQ-1,VAQ-2,VAQ-3,VAQ-4" {
		t.Fatalf("selected %q", got)
	}
	if got := count(); got != "4 selected" {
		t.Fatalf("count %q", got)
	}
	// j then x adds the next row; Esc clears.
	p.key("j")
	p.key("x")
	if got := selectedKeys(p); got != "VAQ-1,VAQ-2,VAQ-3,VAQ-4,VAQ-5" {
		t.Fatalf("after j, x: %q", got)
	}
	p.key(escape)
	p.until(`document.getElementById("vq-bulk").hidden`)
	if got := selectedKeys(p); got != "" {
		t.Fatalf("after Esc: %q", got)
	}

	// Select two, s opens Status, Done moves both.
	p.click(box("VAQ-1"))
	p.click(box("VAQ-2"))
	p.key("s")
	p.until(`document.querySelector('#vq-bulk details[data-menu="bulk-status"]').open`)
	p.click(`#vq-bulk button[name="set"][value="status:Done"]`)
	p.until(`(document.getElementById("vq-toast") || {textContent: ""}).textContent.indexOf("Changed 2 tickets.") >= 0`)
	p.until(`document.getElementById("vq-bulk").hidden`)
	for _, key := range []int64{1, 2} {
		p.until(fmt.Sprintf(`!document.querySelector('#list details[data-list-group="%s"] [data-card="VAQ-%d"]')`, f.status["Todo"].ID, key))
	}
	if got := f.status["Done"].ID; got == "" {
		t.Fatal("no Done status")
	}

	// A change from elsewhere refreshes the list; the selection stays.
	p.click(box("VAQ-3"))
	p.click(box("VAQ-4"))
	f.ticket("Arrives live", "Todo")
	p.until(`document.getElementById("list").textContent.indexOf("Arrives live") >= 0`)
	if got := selectedKeys(p); got != "VAQ-3,VAQ-4" {
		t.Fatalf("after the refresh: %q", got)
	}
	if got := count(); got != "2 selected" {
		t.Fatalf("count after the refresh %q", got)
	}
	p.key(escape)
	p.until(`document.getElementById("vq-bulk").hidden`)

	// A stale row fails alone and stays selected.
	p.click(box("VAQ-5"))
	p.click(box("VAQ-6"))
	release := rec.holdWhen(t, func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/p/VAQ/list") && r.Header.Get("HX-Request") == "true"
	})
	title := "Row 6, edited"
	if _, err := env.Deps.Core.PatchTicket(context.Background(), env.Deps.Actor.ID, f.tickets[5].ID, core.TicketPatch{Title: &title}, 0); err != nil {
		t.Fatal(err)
	}
	p.key("p")
	p.until(`document.querySelector('#vq-bulk details[data-menu="bulk-priority"]').open`)
	p.click(`#vq-bulk button[name="set"][value="priority:2"]`)
	p.until(`(document.getElementById("vq-toast") || {textContent: ""}).textContent.indexOf("Changed 1 of 2 tickets. VAQ-6: ") >= 0`)
	if got := selectedKeys(p); got != "VAQ-6" {
		t.Fatalf("after the stale failure: %q", got)
	}
	if got := count(); got != "1 selected" {
		t.Fatalf("count %q", got)
	}
	release()
	tk, err := env.DB.RQ.GetTicket(context.Background(), f.tickets[4].ID)
	if err != nil || tk.Priority != 2 {
		t.Fatalf("VAQ-5 priority %d (%v)", tk.Priority, err)
	}
}

// Without a selection the keys do nothing on the list.
func TestE2EBulkKeysNeedASelection(t *testing.T) {
	env, _ := bulkWorld(t, 2)
	p := open(t, env, 1280, 800)
	p.goTo("/p/VAQ/list")
	for _, k := range []string{"s", "p", "a", "m", "l", "x"} {
		p.key(k)
	}
	if eval[bool](p, `!!document.querySelector("details[data-menu][open]")`) {
		t.Fatal("a menu opened with nothing selected")
	}
	if !eval[bool](p, `document.getElementById("vq-bulk").hidden`) {
		t.Fatal("the bar shows with nothing selected")
	}
}

// More than 100 rows selected disable the bar.
func TestE2EBulkLimit(t *testing.T) {
	env, _ := bulkWorld(t, 101)
	p := open(t, env, 1280, 800)
	p.goTo("/p/VAQ/list")
	eval[int](p, `Array.from(document.querySelectorAll("input[data-select]")).forEach(function (b) { b.click(); }), 0`)
	p.until(`document.querySelector("[data-bulk-count]").textContent === "101 selected"`)
	if eval[bool](p, `document.querySelector("[data-bulk-limit]").hidden`) {
		t.Fatal("no limit message")
	}
	if got := eval[string](p, `document.querySelector("[data-bulk-limit]").textContent`); got != "Select at most 100 tickets." {
		t.Fatalf("limit %q", got)
	}
	if !eval[bool](p, `Array.from(document.querySelectorAll('#vq-bulk button[type="submit"]')).every(function (b) { return b.disabled; })`) {
		t.Fatal("the bar's buttons stay enabled")
	}
	p.click(box("VAQ-101"))
	p.until(`document.querySelector("[data-bulk-count]").textContent === "100 selected"`)
	if !eval[bool](p, `Array.from(document.querySelectorAll('#vq-bulk button[type="submit"]')).every(function (b) { return !b.disabled; })`) {
		t.Fatal("100 selected should enable the bar")
	}
}

// The bar fits at every width and theme, and its menu opens inside the page.
func TestE2EBulkLayout(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env, _ := bulkWorld(t, 3)
				p := open(t, env, w, 800)
				p.scheme(scheme)
				p.goTo("/p/VAQ/list")
				p.click(box("VAQ-1"))
				p.click(box("VAQ-2"))
				p.until(`!document.getElementById("vq-bulk").hidden`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the page is %d px wide at %d px", sw, w)
				}
				r := p.rect(`#vq-bulk`)
				if r.Left < 0 || r.Right > float64(w) {
					t.Errorf("the bar spans %.0f to %.0f at %d px", r.Left, r.Right, w)
				}
				for _, m := range []string{"bulk-status", "bulk-tags"} {
					p.openDetails(`#vq-bulk details[data-menu="` + m + `"]`)
					pr := p.rect(`#vq-bulk details[data-menu="` + m + `"] > div`)
					if pr.Left < 0 || pr.Right > float64(w) || pr.Top < 0 {
						t.Errorf("%s menu spans %.0f to %.0f, top %.0f at %d px", m, pr.Left, pr.Right, pr.Top, w)
					}
					if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
						t.Errorf("%s menu makes the page %d px wide at %d px", m, sw, w)
					}
				}
			})
		}
	}
}

// Clear selection empties the selection and hides the bar.
func TestE2EBulkClearSelection(t *testing.T) {
	env, _ := bulkWorld(t, 3)
	p := open(t, env, 1280, 800)
	p.goTo("/p/VAQ/list")
	p.click(box("VAQ-1"))
	p.click(box("VAQ-2"))
	p.until(`!document.getElementById("vq-bulk").hidden`)
	p.click(`#vq-bulk [data-bulk-clear]`)
	p.until(`document.getElementById("vq-bulk").hidden`)
	if got := selectedKeys(p); got != "" {
		t.Fatalf("selected %q after Clear selection", got)
	}
}

// The bar posts the version each row had when it was picked (AB-R13): a
// change made elsewhere fails that row alone, though the refresh landed,
// and it stays selected.
func TestE2EBulkPostsPickedVersion(t *testing.T) {
	env, f := bulkWorld(t, 3)
	p := open(t, env, 1280, 800)
	p.goTo("/p/VAQ/list")
	p.click(box("VAQ-1"))
	p.click(box("VAQ-2"))
	title := "Row 2, edited"
	if _, err := env.Deps.Core.PatchTicket(context.Background(), env.Deps.Actor.ID, f.tickets[1].ID, core.TicketPatch{Title: &title}, 0); err != nil {
		t.Fatal(err)
	}
	p.until(`document.getElementById("list").textContent.indexOf("Row 2, edited") >= 0`)
	if got := selectedKeys(p); got != "VAQ-1,VAQ-2" {
		t.Fatalf("after the refresh: %q", got)
	}
	p.key("p")
	p.until(`document.querySelector('#vq-bulk details[data-menu="bulk-priority"]').open`)
	p.click(`#vq-bulk button[name="set"][value="priority:2"]`)
	p.until(`(document.getElementById("vq-toast") || {textContent: ""}).textContent.indexOf("Changed 1 of 2 tickets. VAQ-2: ") >= 0`)
	if got := selectedKeys(p); got != "VAQ-2" {
		t.Fatalf("after the stale failure: %q", got)
	}
	tk, err := env.DB.RQ.GetTicket(context.Background(), f.tickets[0].ID)
	if err != nil || tk.Priority != 2 {
		t.Fatalf("VAQ-1 priority %d (%v)", tk.Priority, err)
	}
}

// A selected row that leaves the shown rows (moved into the closed Done
// group) is unselected, and the bar says so.
func TestE2EBulkRowLeaves(t *testing.T) {
	env, f := bulkWorld(t, 4)
	p := open(t, env, 1280, 800)
	p.goTo("/p/VAQ/list")
	p.click(box("VAQ-3"))
	p.click(box("VAQ-4"))
	if _, err := env.Deps.Core.MoveTicket(context.Background(), env.Deps.Actor.ID, f.tickets[3].ID, f.status["Done"].ID, "", ""); err != nil {
		t.Fatal(err)
	}
	p.until(`document.querySelector("[data-bulk-note]").textContent === "1 selected row changed and was unselected."`)
	if got := selectedKeys(p); got != "VAQ-3" {
		t.Fatalf("selected %q", got)
	}
	if got := eval[string](p, `document.querySelector("[data-bulk-count]").textContent`); got != "1 selected" {
		t.Fatalf("count %q", got)
	}
}

// Re-picking a row takes the version it shows now: after a stale failure
// and a refresh, unticking and ticking it again applies.
func TestE2EBulkRepickTakesCurrentVersion(t *testing.T) {
	env, f := bulkWorld(t, 2)
	p := open(t, env, 1280, 800)
	p.goTo("/p/VAQ/list")
	p.click(box("VAQ-1"))
	p.click(box("VAQ-2"))
	title := "Row 2, edited"
	if _, err := env.Deps.Core.PatchTicket(context.Background(), env.Deps.Actor.ID, f.tickets[1].ID, core.TicketPatch{Title: &title}, 0); err != nil {
		t.Fatal(err)
	}
	p.until(`document.getElementById("list").textContent.indexOf("Row 2, edited") >= 0`)
	apply := func() {
		p.key("p")
		p.until(`document.querySelector('#vq-bulk details[data-menu="bulk-priority"]').open`)
		p.click(`#vq-bulk button[name="set"][value="priority:2"]`)
	}
	apply()
	p.until(`(document.getElementById("vq-toast") || {textContent: ""}).textContent.indexOf("Changed 1 of 2 tickets. VAQ-2: ") >= 0`)
	p.click(box("VAQ-2")) // unpick
	p.click(box("VAQ-2")) // pick again, at the version it shows now
	p.key("a")
	p.until(`document.querySelector('#vq-bulk details[data-menu="bulk-assignee"]').open`)
	p.click(`#vq-bulk button[name="set"][value="assignee:` + env.Deps.Actor.ID + `"]`)
	p.until(`(document.getElementById("vq-toast") || {textContent: ""}).textContent.indexOf("Changed 1 ticket.") >= 0`)
	if got := selectedKeys(p); got != "" {
		t.Fatalf("selected %q after the second apply", got)
	}
}

// With only a note showing and nothing selected, the bar offers no menus.
func TestE2EBulkNoteOnlyHidesMenus(t *testing.T) {
	env, f := bulkWorld(t, 2)
	p := open(t, env, 1280, 800)
	p.goTo("/p/VAQ/list")
	p.click(box("VAQ-2"))
	if _, err := env.Deps.Core.MoveTicket(context.Background(), env.Deps.Actor.ID, f.tickets[1].ID, f.status["Done"].ID, "", ""); err != nil {
		t.Fatal(err)
	}
	p.until(`document.querySelector("[data-bulk-note]").textContent === "1 selected row changed and was unselected."`)
	if !eval[bool](p, `Array.from(document.querySelectorAll("#vq-bulk details[data-menu], #vq-bulk [data-bulk-clear], #vq-bulk [data-bulk-count]")).every(function (el) { return el.offsetParent === null; })`) {
		t.Fatal("the bar offers menus with nothing selected")
	}
}
