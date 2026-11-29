//go:build e2e

package e2e

import (
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-176: Activity's filters live in the address; a later page doesn't
// move when events arrive but says so; an opened row stays open across a
// refresh; and nothing scrolls the page sideways.
func TestE2EActivity(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "VAQ")
				for i := range 105 {
					f.ticket(fmt.Sprintf("Ticket %d", i), "Todo")
				}
				p := open(t, env, w, 900)
				p.scheme(scheme)

				p.goTo("/activity")
				p.until(`document.querySelectorAll("[data-event-row]").length === 100`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("Activity is %d px wide at %d px", sw, w)
				}

				// A Kind from the menu, and its chip.
				p.openDetails(`details[data-menu="kind"]`)
				p.reloaded(func() { p.click(`details[data-menu="kind"] a[href*="kind=comments"]`) }, `location.search.indexOf("kind=comments") >= 0`)
				p.until(`document.querySelector('[aria-label="Remove filter Comments"]') !== null`)
				p.until(`document.getElementById("feed").textContent.indexOf("No events match these filters.") >= 0`)

				// A ticket typed in the box.
				p.goTo("/activity")
				p.typeInto(`input[name="ticket"]`, "vaq-3")
				p.reloaded(func() { p.key("\r") }, `location.search.indexOf("ticket=vaq-3") >= 0`)
				p.until(`document.querySelector('[aria-label="Remove filter VAQ-3"]') !== null`)
				if n := eval[int64](p, `document.querySelectorAll("[data-event-row]").length`); n != 1 {
					t.Errorf("%d rows for VAQ-3, want 1", n)
				}

				// Page 2: a new event is a note and the rows stay.
				p.goTo("/activity")
				p.reloaded(func() { p.click(`[data-page="older"]`) }, `location.search.indexOf("before=") >= 0`)
				first := eval[string](p, `document.querySelector("[data-event-row] details").dataset.keep`)
				rows := eval[int64](p, `document.querySelectorAll("[data-event-row]").length`)
				f.ticket("Late", "Todo")
				p.until(`document.getElementById("feed-new").textContent.indexOf("1 new event · Show") >= 0`)
				if got := eval[string](p, `document.querySelector("[data-event-row] details").dataset.keep`); got != first {
					t.Errorf("the rows moved: %s then %s", first, got)
				}
				if n := eval[int64](p, `document.querySelectorAll("[data-event-row]").length`); n != rows {
					t.Errorf("%d rows, was %d", n, rows)
				}

				// An opened row stays open across a refresh.
				p.goTo("/activity")
				keep := eval[string](p, `document.querySelector("#feed [data-event-row] details").dataset.keep`)
				row := `details[data-keep="` + keep + `"]`
				// The time, not the summary's middle, which may be a link.
				p.toggled(row, func() { p.click(row + " > summary > span:first-child > span:first-child") })
				p.until(`document.querySelector(` + js(row) + `).open`)
				f.ticket("Later", "Todo")
				p.until(`document.getElementById("feed").textContent.indexOf("Later") >= 0`)
				if !eval[bool](p, `document.querySelector('details[data-keep="`+keep+`"]').open`) {
					t.Error("the opened row closed on refresh")
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("Activity is %d px wide at %d px", sw, w)
				}
			})
		}
	}
}
