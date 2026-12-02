package templates

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

func narrowBoard() board.Board {
	return board.Board{
		Project: gen.Project{Key: "VAQ", Name: "Vaquero"},
		Filter:  board.Filter{Milestone: "m1"},
		Active:  []board.Column{{Status: gen.Status{ID: "s2", Name: "Todo", Category: "todo"}}},
		Rails: []board.Column{
			{Status: gen.Status{ID: "s1", Name: "Backlog", Category: "backlog"}, Cards: []board.Card{{Key: "VAQ-1", Title: "Later"}}},
			{Status: gen.Status{ID: "s9", Name: "Cancelled", Category: "cancelled"}},
		},
		Milestones:  []board.MilestoneProgress{{ID: "m1", Name: "Phase 4", Due: "2027-01-31", Done: 1, Total: 3}, {ID: "m2", Name: "Phase 5", Total: 2}},
		NoMilestone: 4,
	}
}

// classOf returns the class attribute of the first element matching tag
// and marker (an attribute that names it).
func classOf(t *testing.T, page, tag, marker string) string {
	t.Helper()
	m := regexp.MustCompile(`<` + tag + `\b[^>]*` + regexp.QuoteMeta(marker) + `[^>]*>`).FindString(page)
	if m == "" {
		t.Fatalf("no <%s %s> in:\n%s", tag, marker, page)
	}
	c := regexp.MustCompile(`class="([^"]*)"`).FindStringSubmatch(m)
	if c == nil {
		t.Fatalf("no class on %s", m)
	}
	return " " + c[1] + " "
}

// VAQ-372: the board has no milestone panel or disclosure; filtered to a
// milestone, one strip above the rails and columns, inside the live #board
// so it follows refreshes, names it with its due day and progress and
// clears only the milestone filter; filtered to none, it counts the open
// tickets without one; unfiltered or to an unknown id, no strip.
func TestBoardMilestoneStrip(t *testing.T) {
	b := narrowBoard()
	b.Filter.Tag, b.Filter.Priority = "ui", -1
	page := html(t, BoardSection(b))
	for _, gone := range []string{"<aside", "data-milestones"} {
		if strings.Contains(page, gone) {
			t.Errorf("the board still has %s", gone)
		}
	}
	start := strings.Index(page, "<div data-milestone-strip")
	if start < 0 || start > strings.Index(page, "data-rail=") {
		t.Fatalf("no strip before the rails:\n%s", page)
	}
	strip := page[start : start+strings.Index(page[start:], "</div>")]
	text := strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(strip, " ")), " ")
	if want := "Phase 4 · 2027-01-31 · 1 of 3 done 1 of 3"; text != want {
		t.Errorf("strip reads %q, want %q", text, want)
	}
	for _, want := range []string{`<progress value="1" max="3"`, `href="/p/VAQ/board?tag=ui"`, `aria-label="Clear the milestone filter"`} {
		if !strings.Contains(strip, want) {
			t.Errorf("strip lacks %s:\n%s", want, strip)
		}
	}
	b.Filter.Milestone = "none"
	page = html(t, BoardSection(b))
	if !strings.Contains(page, "No milestone</span> · 4 open") || !strings.Contains(page, `href="/p/VAQ/board?tag=ui"`) {
		t.Errorf("no-milestone strip:\n%s", page)
	}
	for _, m := range []string{"", "gone"} {
		b.Filter.Milestone = m
		if page := html(t, BoardSection(b)); strings.Contains(page, "data-milestone-strip") {
			t.Errorf("milestone %q: a strip", m)
		}
	}
}
