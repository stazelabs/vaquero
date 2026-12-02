//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// projectsFixture is two projects: PRJ with a long name and description, a ready
// ticket and an open milestone, and OTH with nothing.
func projectsFixture(t *testing.T) (*webtest.Env, *fixture) {
	env := webtest.New(t)
	f := newProject(t, env, "PRJ")
	ctx := context.Background()
	desc := "A description long enough to need more than two lines on a phone, so the card has to cut it off somewhere sensible rather than letting it run on and on down the page."
	name := "A project name long enough to be cut on a phone"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Name: &name, Description: &desc}); err != nil {
		t.Fatal(err)
	}
	m, err := env.Deps.Core.CreateMilestone(ctx, env.Deps.Actor.ID, f.project.ID, core.MilestoneInput{Name: "Beta launch"})
	if err != nil {
		t.Fatal(err)
	}
	f.ticket("Ready to go", "", func(in *core.TicketInput) { in.MilestoneID = m.ID })
	f.ticket("Shipped", "Done", func(in *core.TicketInput) { in.MilestoneID = m.ID })
	newProject(t, env, "OTH")
	return env, f
}

// noSideScroll fails when the page is wider than the screen.
func noSideScroll(t *testing.T, p *page, w int64) {
	t.Helper()
	if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
		t.Fatalf("the page is %d px wide at %d px", sw, w)
	}
}

// projectRowsTwoLines fails unless every project row (VAQ-364) is two
// lines, one under the other, each one line high inside the screen, the
// second starting where the first does, row after row.
func projectRowsTwoLines(t *testing.T, p *page, w int64) {
	t.Helper()
	type box struct {
		Key                      string
		Top, Bottom, Left, Right float64
		Line                     float64
	}
	lines := eval[[]box](p, `Array.prototype.concat.apply([], Array.prototype.map.call(document.querySelectorAll("[data-project-row]"), function (row) {
		return Array.prototype.map.call(row.querySelectorAll("[data-row-line]"), function (l) {
			var r = l.getBoundingClientRect();
			return {Key: row.dataset.projectRow, Top: r.top, Bottom: r.bottom, Left: r.left, Right: r.right, Line: parseFloat(getComputedStyle(l).lineHeight)};
		});
	}))`)
	if len(lines) == 0 || len(lines)%2 != 0 {
		t.Fatalf("%d row lines at %d px, want two a row", len(lines), w)
	}
	for i := 0; i < len(lines); i += 2 {
		a, b := lines[i], lines[i+1]
		if a.Key != b.Key {
			t.Fatalf("row %s has one line", a.Key)
		}
		if a.Bottom > b.Top+0.5 {
			t.Errorf("%s: the lines overlap at %d px: %+v %+v", a.Key, w, a, b)
		}
		for n, l := range []box{a, b} {
			if l.Bottom-l.Top > 1.5*l.Line || l.Left < 0 || l.Right > float64(w) {
				t.Errorf("%s: line %d isn't one line inside the screen at %d px: %+v", a.Key, n+1, w, l)
			}
		}
		if b.Left != a.Left || a.Left != lines[0].Left {
			t.Errorf("%s: the lines start at %.1f and %.1f px, the first row's at %.1f", a.Key, a.Left, b.Left, lines[0].Left)
		}
	}
}

// gearInCorner fails unless item's gear is shown in its top right
// corner, inside the screen, and opens the settings.
func gearInCorner(t *testing.T, p *page, item, gear string, w int64) {
	t.Helper()
	sel := item + " " + gear
	if !eval[bool](p, visible(sel)) {
		t.Fatalf("no gear in %s", item)
	}
	g, box := p.rect(sel), p.rect(item)
	if g.Right > box.Right || g.Right < box.Right-16 || g.Top < box.Top || g.Top > box.Top+16 || g.Right > float64(w) {
		t.Errorf("the gear %+v isn't in %s's top right corner %+v at %d px", g, item, box, w)
	}
}

// VAQ-102: the projects page's cards and list at phone and desktop
// widths, light and dark. Neither scrolls sideways, the card cuts its
// description at two lines, the row is two lines (VAQ-364), each has a
// gear to its settings in its top right corner (VAQ-365), and the view
// switch is remembered.
func TestE2EProjectsCardsAndList(t *testing.T) {
	for _, w := range []int64{320, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env, _ := projectsFixture(t)
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/")
				card := `[data-project-card="PRJ"]`
				if !eval[bool](p, visible(card)) || !eval[bool](p, visible(`[data-project-card="OTH"]`)) {
					t.Fatal("no cards")
				}
				noSideScroll(t, p, w)
				if r := p.rect(card); r.Right > float64(w) || r.Left < 0 {
					t.Fatalf("the card runs %.0f..%.0f px at %d px", r.Left, r.Right, w)
				}
				if clamp := eval[string](p, `getComputedStyle(document.querySelector('[data-project-card="PRJ"] [data-description]')).webkitLineClamp`); clamp != "2" {
					t.Fatalf("card description clamp %q, want 2", clamp)
				}
				// The card's colours follow the scheme.
				bg := `getComputedStyle(document.querySelector('[data-project-card="PRJ"]')).backgroundColor`
				light := eval[string](p, bg)
				other := map[string]string{"light": "dark", "dark": "light"}[scheme]
				p.scheme(other)
				if again := eval[string](p, bg); again == light {
					t.Fatalf("the card looks the same in %s and %s: %q", scheme, other, light)
				}
				p.scheme(scheme)

				// The gear sits in the card's top right corner (VAQ-365).
				gearInCorner(t, p, card, `a[data-project-settings="PRJ"]`, w)

				// Switch to the list; it is remembered.
				p.reloaded(func() { p.click(`a[href="/?view=list"]`) }, `!!document.querySelector('[data-project-row="PRJ"]')`)
				p.goTo("/")
				row := `[data-project-row="PRJ"]`
				if !eval[bool](p, visible(row)) {
					t.Fatal("the list isn't remembered")
				}
				noSideScroll(t, p, w)
				if r := p.rect(row); r.Right > float64(w) {
					t.Fatalf("the row runs to %.0f px at %d px", r.Right, w)
				}
				projectRowsTwoLines(t, p, w)
				gearInCorner(t, p, row, `a[data-project-settings="PRJ"]`, w)
				d := `document.querySelector('[data-project-row="PRJ"] [data-description]')`
				if !eval[bool](p, d+`.scrollWidth > `+d+`.clientWidth`) {
					t.Fatal("the row's long description isn't cut")
				}
				p.reloaded(func() { p.click(row + ` a[data-project-settings]`) }, `location.pathname === "/p/PRJ/settings"`)
				p.goTo("/?view=cards")
			})
		}
	}
}

// VAQ-102: the project's icon shows in the project header, the ticket
// page's breadcrumb, and beside the project in search results.
func TestE2EIconInHeaderAndBreadcrumb(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "ICO")
	if _, err := env.Deps.Core.SetProjectIcon(context.Background(), env.Deps.Actor.ID, f.project.ID, core.IconKindGlyph, "rocket", nil); err != nil {
		t.Fatal(err)
	}
	f.ticket("Findable rocket ticket", "")
	p := open(t, env, 1280, 900)
	for _, tc := range []struct{ path, sel string }{
		{"/p/ICO", `[data-project-header] [data-glyph="rocket"]`},
		{"/p/ICO/board", `[data-project-header] [data-glyph="rocket"]`},
		{"/t/ICO-1", `[data-breadcrumb] [data-glyph="rocket"]`},
		{"/search?q=findable", `[data-card="ICO-1"] [data-glyph="rocket"]`},
	} {
		p.goTo(tc.path)
		if !eval[bool](p, visible(tc.sel)) {
			t.Errorf("%s: no visible %s", tc.path, tc.sel)
		}
	}
}
