//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-261: each ticket in a Focus run group shows its status as a chip. The
// chip stays inside its row, the title truncates rather than pushing it off
// and keeps at least 40 px to read (below lg the chip is its icon, the name
// for screen readers), and nothing is wider than the viewport.
func TestE2EFocusRunGroupStatus(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			env := webtest.New(t)
			ctx := context.Background()
			f := newProject(t, env, "RUN")
			inProgress := f.ticket("A ticket in progress with a rather long title that has to be cut somewhere on a phone", "")
			inReview := f.ticket("A ticket in review with a rather long title that has to be cut somewhere on a phone", "")
			if _, err := env.Deps.Core.CreateRun(ctx, env.Deps.Actor.ID, f.project.ID, core.RunInput{Name: "run-with-a-name-that-is-quite-long-for-x", TicketIDs: []string{inProgress.ID, inReview.ID}}); err != nil {
				t.Fatal(err)
			}
			if _, err := env.Deps.Core.MoveTicket(ctx, env.Deps.Actor.ID, inReview.ID, f.status["In review"].ID, "", ""); err != nil {
				t.Fatal(err)
			}
			p := open(t, env, w, 900)
			p.goTo("/p/RUN")
			p.until(`document.querySelectorAll("[data-run-group] ~ ol [data-card-status]").length === 2`)
			if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
				t.Errorf("Focus is %d px wide at %d px", sw, w)
			}
			for _, want := range []string{"In progress", "In review"} {
				if !eval[bool](p, fmt.Sprintf(`(function () {
					var chips = Array.from(document.querySelectorAll("[data-card-status]")).filter(function (c) { return c.textContent.trim() === %q; });
					if (chips.length !== 1) { return false; }
					var chip = chips[0].getBoundingClientRect();
					var row = chips[0].closest("li[data-card]").getBoundingClientRect();
					var title = chips[0].closest("li[data-card]").querySelector("span.flex-1.truncate").getBoundingClientRect();
					return chip.width > 0 && title.width >= 40 && chip.left >= row.left && chip.right <= row.right + 1 &&
						chip.right <= window.innerWidth && title.right <= chip.left + 1;
				})()`, want)) {
					t.Errorf("the %s chip is not visible in its row at %d px", want, w)
				}
			}
		})
	}
}
