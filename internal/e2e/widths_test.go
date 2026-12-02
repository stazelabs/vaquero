//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// The board at true phone, tablet and desktop widths, light and dark.
// Tailwind's md starts at 768 px: below it an open rail overlays the
// columns. Milestones are in the filter row's Milestone menu at every
// width (VAQ-372).

func widthFixture(t *testing.T) (*webtest.Env, *fixture) {
	env := webtest.New(t)
	f := newProject(t, env, "WEB")
	ctx := context.Background()
	beta, err := env.Deps.Core.CreateMilestone(ctx, env.Deps.Actor.ID, f.project.ID, core.MilestoneInput{Name: "Beta launch"})
	if err != nil {
		t.Fatal(err)
	}
	later, err := env.Deps.Core.CreateMilestone(ctx, env.Deps.Actor.ID, f.project.ID, core.MilestoneInput{Name: "Later"})
	if err != nil {
		t.Fatal(err)
	}
	in := func(id string) func(*core.TicketInput) { return func(in *core.TicketInput) { in.MilestoneID = id } }
	f.ticket("Ship the beta", "", in(beta.ID))                                                                                                         // WEB-1
	f.ticket("Plan what comes later", "", in(later.ID))                                                                                                // WEB-2
	f.ticket("A ticket whose title is long enough to wrap across several lines of a narrow card and then some more words", "In progress", in(beta.ID)) // WEB-3
	f.ticket("Someday maybe", "Backlog")                                                                                                               // WEB-4
	f.ticket("Another idea", "Backlog")                                                                                                                // WEB-5
	f.ticket("Dropped", "Cancelled")                                                                                                                   // WEB-6
	// A title with a word too long for a phone, the way a code path or a
	// URL is: it wraps rather than widening the page (VAQ-140).
	f.ticket("Check internal/e2e/widths_test.go::TestPhoneWidthNoSidewaysScroll_at_every_phone_width", "") // WEB-7
	f.ticket("Someday_rename_internal/web/handlers/api_search_test.go_without_any_spaces", "Backlog")      // WEB-8
	// A description holding a wide table (VAQ-203): it scrolls in its own box.
	row := func(c string) string {
		return strings.Repeat("| "+c+"_long_cell_text ", 6) + "|\n"
	}
	table := row("head") + "|---|---|---|---|---|---|\n" + row("alpha") + row("bravo")
	f.ticket("Ticket with a wide table", "", func(in *core.TicketInput) { in.Body = table }) // WEB-9
	return env, f
}

func rail(f *fixture, status string) string {
	return `details[data-rail="` + f.status[status].ID + `"]`
}

func visible(sel string) string {
	return `(function () { var el = document.querySelector(` + js(sel) + `); return !!el && el.checkVisibility(); })()`
}

const milestoneMenu = `details[data-menu="milestone"]`

// milestonesInTheMenu checks the board has no milestone panel or
// disclosure, and that the Milestone menu lists the milestones with their
// progress, filters the board, names its choice on its button and in the
// strip above the columns, whose clear removes only the milestone.
func milestonesInTheMenu(t *testing.T, p *page) {
	if eval[bool](p, `!!document.querySelector('aside[aria-label="Milestones"], details[data-milestones], [data-milestone-strip]')`) {
		t.Fatal("the unfiltered board has a milestone panel, disclosure or strip")
	}
	p.openDetails(milestoneMenu)
	item := milestoneMenu + ` li[data-menu-item="Beta launch"] a`
	if !eval[bool](p, visible(item+` progress`)) {
		t.Fatal("the open menu shows no Beta launch item with its bar")
	}
	p.reloaded(func() { p.click(item) }, `location.search.indexOf("milestone=") >= 0`)
	words := func(sel string) string {
		return strings.Join(strings.Fields(eval[string](p, `document.querySelector(`+js(sel)+`).textContent`)), " ")
	}
	if got := words(milestoneMenu + " > summary"); got != "Milestone: Beta launch" {
		t.Fatalf("the menu's button reads %q", got)
	}
	if got := words("[data-milestone-strip]"); !strings.HasPrefix(got, "Beta launch · 0 of 2 done") {
		t.Fatalf("the strip reads %q", got)
	}
	p.until(`!!document.querySelector('[data-card="WEB-1"]') && !!document.querySelector('[data-card="WEB-3"]') && !document.querySelector('[data-card="WEB-2"]')`)
	p.reloaded(func() { p.click(`[data-milestone-strip] a[aria-label="Clear the milestone filter"]`) },
		`location.search === "" && !document.querySelector("[data-milestone-strip]") && !!document.querySelector('[data-card="WEB-2"]')`)
}

// overlays reports whether the rail's open panel is lifted over the
// columns (absolute, and crossing the columns' box).
func overlays(p *page, f *fixture, status string) bool {
	return eval[bool](p, fmt.Sprintf(`(function () {
		var panel = document.querySelector('[data-rail-panel="%s"]');
		var cols = document.querySelector("[data-board-scroll]").getBoundingClientRect();
		var r = panel.getBoundingClientRect();
		return getComputedStyle(panel).position === "absolute" &&
			r.left < cols.right && r.right > cols.left && r.top < cols.bottom && r.bottom > cols.top;
	})()`, f.status[status].ID))
}

func isOpen(sel string) string { return `document.querySelector(` + js(sel) + `).open` }

func focusedOn(sel string) string {
	return `document.activeElement === document.querySelector(` + js(sel) + `)`
}

func TestNarrowBoard(t *testing.T) {
	for _, w := range []int64{375, 767, 768} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			env, f := widthFixture(t)
			p := open(t, env, w, 900)
			p.goTo("/p/WEB/board")
			milestonesInTheMenu(t, p)

			p.goTo("/p/WEB/board")
			backlog, cancelled := rail(f, "Backlog"), rail(f, "Cancelled")
			p.openDetails(backlog)
			if w >= 768 {
				// From md, rails open in place, and more than one can be open.
				if overlays(p, f, "Backlog") {
					t.Fatal("the backlog rail overlays the columns from md")
				}
				p.openDetails(cancelled)
				if !eval[bool](p, isOpen(backlog)) {
					t.Fatal("opening the cancelled rail closed the backlog rail from md")
				}
				return
			}
			if !overlays(p, f, "Backlog") {
				t.Fatal("the open backlog rail doesn't overlay the columns")
			}

			// Its Close button closes it and puts focus on its strip.
			p.toggled(backlog, func() { p.click(backlog + " [data-rail-close]") })
			p.until(`!` + isOpen(backlog))
			p.until(focusedOn(backlog + " > summary"))

			// Escape does the same.
			p.openDetails(cancelled)
			if !overlays(p, f, "Cancelled") {
				t.Fatal("the open cancelled rail doesn't overlay the columns")
			}
			p.toggled(cancelled, func() { p.key(escape) })
			p.until(`!` + isOpen(cancelled))
			p.until(focusedOn(cancelled + " > summary"))

			// Opening one rail closes the other.
			p.openDetails(backlog)
			p.toggled(backlog, func() { p.openDetails(cancelled) })
			p.until(isOpen(cancelled) + ` && !` + isOpen(backlog))

			// A live refresh keeps the open rail open.
			p.markBoard()
			f.ticket("Arrives live", "Backlog")
			// The new board is swapped in, then app.js reopens the rail
			// once htmx settles.
			p.until(boardSwapped + ` && document.getElementById("board").textContent.indexOf("Arrives live") >= 0 && ` + isOpen(cancelled))
			if eval[bool](p, isOpen(backlog)) {
				t.Fatal("the live refresh opened the backlog rail too")
			}
			if !overlays(p, f, "Cancelled") {
				t.Fatal("after the refresh the cancelled rail doesn't overlay the columns")
			}
		})
	}
}

// Two rails opened back to back below md, before the first one's toggle
// event has run (VAQ-141): the rail opened last stays open.
func TestNarrowRailsOpenedBackToBack(t *testing.T) {
	env, f := widthFixture(t)
	p := open(t, env, 375, 900)
	p.goTo("/p/WEB/board")
	backlog, cancelled := rail(f, "Backlog"), rail(f, "Cancelled")
	p.toggled(cancelled, func() {
		eval[bool](p, `(function () {
			document.querySelector(`+js(backlog+" > summary")+`).click();
			document.querySelector(`+js(cancelled+" > summary")+`).click();
			return true;
		})()`)
	})
	// One more task, for any toggle event queued by app.js's answer.
	eval[bool](p, `(window.vqTicked = false, setTimeout(function () { window.vqTicked = true; }, 50), true)`)
	p.until(`window.vqTicked`)
	if !eval[bool](p, isOpen(cancelled)) || eval[bool](p, isOpen(backlog)) {
		t.Fatalf("backlog open %v, cancelled open %v; want only the cancelled rail, opened last, open",
			eval[bool](p, isOpen(backlog)), eval[bool](p, isOpen(cancelled)))
	}
}

func TestWideBoard(t *testing.T) {
	env, f := widthFixture(t)
	p := open(t, env, 1280, 900)
	p.goTo("/p/WEB/board")
	milestonesInTheMenu(t, p)
	backlog, cancelled := rail(f, "Backlog"), rail(f, "Cancelled")
	p.openDetails(backlog)
	if overlays(p, f, "Backlog") {
		t.Fatal("the backlog rail overlays the columns at 1280 px")
	}
	if !eval[bool](p, visible(`[data-card="WEB-4"]`)) {
		t.Fatal("the open backlog rail doesn't show its cards")
	}
	p.openDetails(cancelled)
	if !eval[bool](p, isOpen(backlog)) {
		t.Fatal("opening the cancelled rail closed the backlog rail at 1280 px")
	}
	// Escape is for narrow screens only.
	p.key(escape)
	if !eval[bool](p, isOpen(backlog)+` && `+isOpen(cancelled)) {
		t.Fatal("Escape closed a rail at 1280 px")
	}
}

// A closed rail's label, icon, name and count, lies inside its strip and
// is centred across it within 1 px (VAQ-366), on load and after the rail
// is opened and closed again.
func TestClosedRailLabelInsideItsStrip(t *testing.T) {
	eachLayout(t, func(t *testing.T, w int64, sc string) {
		env, f := widthFixture(t)
		p := openSized(t, env, w, sc)
		p.goTo("/p/WEB/board")
		for _, st := range []string{"Backlog", "Cancelled"} {
			sel := rail(f, st)
			railLabelInside(t, p, sel, st+" on load")
			p.openDetails(sel)
			p.toggled(sel, func() { p.click(sel + " > summary") })
			p.until(`!` + isOpen(sel))
			railLabelInside(t, p, sel, st+" opened and closed")
		}
	})
}

// railLabelInside checks the closed rail sel: the box around everything
// its label draws (the icon and the text, each measured) lies inside the
// strip, and its centre is the strip's within 1 px.
func railLabelInside(t *testing.T, p *page, sel, when string) {
	t.Helper()
	type boxes struct{ Strip, Label rectangle }
	b := eval[boxes](p, `(function () {
		var d = document.querySelector(`+js(sel)+`), l = d.querySelector("[data-rail-label]");
		var s = d.getBoundingClientRect(), r = l.getBoundingClientRect();
		var u = {left: r.left, right: r.right, top: r.top, bottom: r.bottom};
		function add(q) {
			if (q.width === 0 && q.height === 0) { return; }
			u.left = Math.min(u.left, q.left); u.right = Math.max(u.right, q.right);
			u.top = Math.min(u.top, q.top); u.bottom = Math.max(u.bottom, q.bottom);
		}
		l.querySelectorAll("svg").forEach(function (g) { add(g.getBoundingClientRect()); });
		var rg = document.createRange();
		rg.selectNodeContents(l);
		add(rg.getBoundingClientRect());
		return {
			Strip: {Left: s.left, Right: s.right, Top: s.top, Bottom: s.bottom},
			Label: {Left: u.left, Right: u.right, Top: u.top, Bottom: u.bottom}
		};
	})()`)
	s, l := b.Strip, b.Label
	if l.Left < s.Left || l.Right > s.Right || l.Top < s.Top || l.Bottom > s.Bottom {
		t.Errorf("%s: the label %+v spills past its strip %+v", when, l, s)
	}
	if d := math.Abs((l.Left + l.Right - s.Left - s.Right) / 2); d > 1 {
		t.Errorf("%s: the label is %.1f px off the strip's centre (label %+v, strip %+v)", when, d, l, s)
	}
}

// rectangle is a box's edges in CSS pixels.
type rectangle struct{ Left, Right, Top, Bottom float64 }

// At 1280 px with both rails open, every
// active and done column keeps its full width; the columns scroll sideways
// instead (VAQ-142).
func TestWideBoardColumnsKeepTheirWidth(t *testing.T) {
	env, f := widthFixture(t)
	f.ticket("Shipped already", "Done")
	f.ticket("Being reviewed", "In review")
	p := open(t, env, 1280, 900)
	p.goTo("/p/WEB/board")
	p.openDetails(rail(f, "Backlog"))
	p.openDetails(rail(f, "Cancelled"))
	type col struct {
		Name  string
		Width float64
	}
	cols := eval[[]col](p, `Array.prototype.map.call(document.querySelectorAll("[data-board-scroll] > section"), function (s) {
		return {Name: s.getAttribute("aria-label"), Width: s.getBoundingClientRect().width};
	})`)
	if len(cols) < 4 {
		t.Fatalf("columns = %+v, want todo, in progress, in review and done", cols)
	}
	// 16rem, the width a card is drawn for (w-64).
	const minimum = 256
	for _, c := range cols {
		if c.Width < minimum {
			t.Errorf("the %s column is %.0f px wide, want at least %d", c.Name, c.Width, minimum)
		}
	}
	if w := eval[int64](p, `document.documentElement.scrollWidth`); w > 1280 {
		t.Errorf("the page is %d px wide at 1280 px; the columns should scroll in their own box", w)
	}
	if !eval[bool](p, `(function () { var s = document.querySelector("[data-board-scroll]"); return s.scrollWidth > s.clientWidth; })()`) {
		t.Error("the columns don't scroll sideways though they can't all fit")
	}
}

// colours are computed colours on the page and what the theme tokens
// resolve to in the scheme in force.
type colours struct {
	Dark                       bool
	BodyBg, BodyInk, CardBg    string
	ColumnBg                   string
	Paper, Ink, PaperAlt, Line string
	CardBorder                 string
}

func TestThemeLightAndDark(t *testing.T) {
	env, _ := widthFixture(t)
	got := map[string]colours{}
	for _, scheme := range []string{"light", "dark"} {
		p := open(t, env, 1280, 900)
		p.scheme(scheme)
		p.goTo("/p/WEB/board")
		// Each token is resolved on a probe element through the CSSOM
		// (allowed by the CSP, unlike a style attribute).
		c := eval[colours](p, `(function () {
			function token(name) {
				var d = document.createElement("div");
				d.style.color = "var(" + name + ")";
				document.body.appendChild(d);
				var v = getComputedStyle(d).color;
				d.remove();
				return v;
			}
			var body = getComputedStyle(document.body);
			var card = getComputedStyle(document.querySelector("[data-card]"));
			var col = getComputedStyle(document.querySelector("[data-board-scroll] > section"));
			return {
				Dark: matchMedia("(prefers-color-scheme: dark)").matches,
				BodyBg: body.backgroundColor, BodyInk: body.color,
				CardBg: card.backgroundColor, CardBorder: card.borderTopColor,
				ColumnBg: col.backgroundColor,
				Paper: token("--color-paper"), Ink: token("--color-ink"),
				PaperAlt: token("--color-paper-alt"), Line: token("--color-line")
			};
		})()`)
		if c.Dark != (scheme == "dark") {
			t.Fatalf("%s: prefers-color-scheme: dark matches = %v", scheme, c.Dark)
		}
		for _, chk := range []struct{ what, got, want string }{
			{"body background", c.BodyBg, c.Paper},
			{"body text", c.BodyInk, c.Ink},
			{"card background", c.CardBg, c.Paper},
			{"card border", c.CardBorder, c.Line},
			{"column background", c.ColumnBg, c.PaperAlt},
		} {
			if chk.got != chk.want {
				t.Errorf("%s: %s = %s, want the token's %s", scheme, chk.what, chk.got, chk.want)
			}
		}
		got[scheme] = c
	}
	if got["light"].Paper == got["dark"].Paper || got["light"].Ink == got["dark"].Ink {
		t.Fatalf("paper and ink are the same in light and dark: %+v", got)
	}
}

// At 320 and 375 px no page is wider than the screen (VAQ-128,
// VAQ-140). The board's columns scroll sideways inside their own box; the
// page itself never does.
func TestPhoneWidthNoSidewaysScroll(t *testing.T) {
	env, _ := widthFixture(t)
	empty := webtest.New(t) // the projects page with no projects
	idle := idleFixture(t)
	for _, w := range []int64{320, 375} {
		t.Run(fmt.Sprint(w), func(t *testing.T) { phoneWidth(t, env, empty, idle, w) })
	}
}

// idleFixture is a project left mid-task four days ago (VAQ-346), so its
// Focus opens with where it stopped: long titles and lines, a question
// and an unmerged run.
func idleFixture(t *testing.T) *webtest.Env {
	t.Helper()
	env := webtest.New(t)
	f := newProject(t, env, "IDL")
	ctx := context.Background()
	a, err := env.Deps.Core.EnsureAgent(ctx, env.Deps.Actor.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	long := "Import every row from the customer's comma-separated export, keeping the original identifiers"
	tk := f.ticket(long, "In progress")
	f.ticket(long+" again", "")
	if _, err := env.Deps.Core.AddWorkLog(ctx, a.ID, tk.ID, "Parser done; dedupe not started: "+strings.Repeat("unbroken", 12)); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.AddWorkLogKind(ctx, a.ID, tk.ID, core.WorkLogNext, "Dedupe the rows by their identifiers, then write the export's tests."); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.AskDecision(ctx, a.ID, core.DecisionInput{ProjectID: f.project.ID, Kind: core.DecisionQuestion,
		Question: "Keep everything in one SQLite file, or move the import staging tables to Postgres?", Options: []core.Option{{Label: "SQLite"}, {Label: "Postgres"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.CreateRun(ctx, env.Deps.Actor.ID, f.project.ID, core.RunInput{Name: "import-run", Branch: "feature/import-every-row-from-the-customers-export"}); err != nil {
		t.Fatal(err)
	}
	// A long ruling, folded to two lines in the inbox (VAQ-370).
	if _, err := env.Deps.Core.RecordRuling(ctx, a.ID, core.DecisionInput{ProjectID: f.project.ID, Kind: core.DecisionRuling,
		Question: "Should the importer keep the customer's original identifiers alongside ours, or replace them outright when they clash?",
		Options:  []core.Option{{Label: "Keep both identifiers side by side"}, {Label: "Replace"}}},
		core.Answer{Option: "Keep both identifiers side by side"}); err != nil {
		t.Fatal(err)
	}
	env.SetClock(webtest.Start.Add(4 * 24 * time.Hour))
	return env
}

func phoneWidth(t *testing.T, env, empty, idle *webtest.Env, width int64) {
	ip := open(t, idle, width, 800)
	ip.goTo("/p/IDL")
	if !eval[bool](ip, `!!document.querySelector("[data-stopped]")`) {
		t.Errorf("the idle project's Focus doesn't show where it stopped")
	}
	for _, c := range []struct {
		env   *webtest.Env
		paths []string
	}{
		{empty, []string{"/"}},
		{idle, []string{"/p/IDL", "/inbox"}},
		{env, []string{
			"/", "/p/WEB", "/p/WEB?tag=ui&priority=2&mine=1", "/p/WEB/board", "/p/WEB/board?tag=ui&priority=2&mine=1", "/p/WEB/board?milestone=none", "/p/WEB/list", "/p/WEB/new", "/p/WEB/settings",
			"/t/WEB-3", "/t/WEB-7", "/t/WEB-1?edit=description", "/projects/new", "/search?q=beta", "/search?q=check", "/activity",
			"/t/WEB-9", "/inbox", "/p/WEB/trail", "/my", "/help", "/help/cli", "/help/api", "/help/keyboard-shortcuts", "/admin", "/admin/tokens", "/about/licenses",
		}},
	} {
		p := open(t, c.env, width, 800)
		for _, path := range c.paths {
			p.goTo(path)
			if w := eval[int64](p, `document.documentElement.scrollWidth`); w > width {
				t.Errorf("%s is %d px wide at %d px", path, w, width)
			}
		}
	}
	// The projects list is two lines a row (VAQ-364).
	lp := open(t, env, width, 800)
	lp.goTo("/?view=list")
	if w := eval[int64](lp, `document.documentElement.scrollWidth`); w > width {
		t.Errorf("/?view=list is %d px wide at %d px", w, width)
	}
	projectRowsTwoLines(t, lp, width)
	// A ruling's two lines (VAQ-370) stack inside the row, one line each.
	ip.goTo("/inbox")
	type box struct{ Top, Bottom, Left, Right, Line float64 }
	lines := eval[[]box](ip, `Array.prototype.map.call(document.querySelectorAll("[data-ruling] > summary > span"), function (s) {
		var r = s.getBoundingClientRect();
		return {Top: r.top, Bottom: r.bottom, Left: r.left, Right: r.right, Line: parseFloat(getComputedStyle(s).lineHeight)};
	})`)
	if len(lines) != 2 {
		t.Fatalf("the ruling's row has %d lines, want 2", len(lines))
	}
	if lines[0].Bottom > lines[1].Top+0.5 {
		t.Errorf("the ruling's lines overlap at %d px: %+v", width, lines)
	}
	for i, l := range lines {
		if l.Bottom-l.Top > l.Line+0.5 || l.Left < 0 || l.Right > float64(width) {
			t.Errorf("the ruling's line %d isn't one line inside the screen at %d px: %+v", i+1, width, l)
		}
	}
	// The wide table scrolls inside its own box, not the page (VAQ-203).
	tp := open(t, env, width, 800)
	tp.goTo("/t/WEB-9")
	if !eval[bool](tp, `(function () { var t = document.querySelector(".prose-vq table"); return !!t && t.scrollWidth > t.clientWidth; })()`) {
		t.Errorf("the wide table doesn't scroll inside its own box at %d px", width)
	}
	// An open rail's cards overlay the columns, and fit too.
	p := open(t, env, width, 800)
	p.goTo("/p/WEB/board")
	for _, d := range []string{"details[data-rail]:first-of-type", milestoneMenu} {
		p.openDetails(d)
		if w := eval[int64](p, `document.documentElement.scrollWidth`); w > width {
			t.Errorf("the board with %s open is %d px wide at %d px", d, w, width)
		}
	}
	// Filtered to a milestone, the strip above the columns fits on one line.
	p.reloaded(func() { p.click(milestoneMenu + ` li[data-menu-item="Beta launch"] a`) }, `!!document.querySelector("[data-milestone-strip]")`)
	strip := eval[rect](p, `(function () { var r = document.querySelector("[data-milestone-strip]").getBoundingClientRect(); return {Left: r.left, Width: r.width, Height: r.height}; })()`)
	if w := eval[int64](p, `document.documentElement.scrollWidth`); w > width || strip.Left < 0 || strip.Left+strip.Width > float64(width) || strip.Height > 24 {
		t.Errorf("the milestone strip at %d px: %+v, page %d px wide", width, strip, w)
	}
}
