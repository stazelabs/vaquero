package templates

import (
	"regexp"
	"strings"
	"testing"
)

// VAQ-31: below md an open rail's cards overlay the columns, beside the
// rail's strip, with a close control; at md and up the rail opens in place
// as before.
func TestBoardRailOverlaysBelowMd(t *testing.T) {
	b := narrowBoard()
	page := html(t, BoardSection(b))
	for _, side := range []struct{ id, edge string }{{"s1", "max-md:left-full"}, {"s9", "max-md:right-full"}} {
		d := classOf(t, page, "details", `data-rail="`+side.id+`"`)
		for _, want := range []string{" relative ", " md:open:w-64 "} {
			if !strings.Contains(d, want) {
				t.Errorf("rail %s class %q lacks %q", side.id, d, want)
			}
		}
		if strings.Contains(d, " open:w-64 ") {
			t.Errorf("rail %s widens below md: %q", side.id, d)
		}
		p := classOf(t, page, "div", `data-rail-panel="`+side.id+`"`)
		for _, want := range []string{" max-md:absolute ", " max-md:top-0 ", " max-md:z-20 ", " max-md:w-64 ", " max-md:bg-paper-alt ", " " + side.edge + " "} {
			if !strings.Contains(p, want) {
				t.Errorf("rail %s panel class %q lacks %q", side.id, p, want)
			}
		}
	}
	if n := strings.Count(page, "data-rail-close"); n != 2 {
		t.Fatalf("%d close controls, want 2", n)
	}
	btn := regexp.MustCompile(`<button[^>]*data-rail-close[^>]*>`).FindString(page)
	for _, want := range []string{`type="button"`, `aria-label="Close Backlog"`} {
		if !strings.Contains(btn, want) {
			t.Errorf("close control %q lacks %q", btn, want)
		}
	}
	// The close control's row is hidden from md up; the button itself
	// doesn't repeat it.
	i := strings.Index(page, btn)
	if row := page[strings.LastIndex(page[:i], "<div"):i]; !strings.Contains(row, "md:hidden") || strings.Contains(btn, "md:hidden") {
		t.Errorf("close control row %q, button %q: md:hidden belongs on the row only", row, btn)
	}
	label := classOf(t, page, "span", "data-rail-label")
	if !strings.Contains(label, " [writing-mode:vertical-rl] ") || !strings.Contains(label, " md:group-open:[writing-mode:horizontal-tb] ") ||
		strings.Contains(label, " group-open:[writing-mode:horizontal-tb] ") {
		t.Errorf("label class %q: an open rail turns sideways from md only", label)
	}
	// VAQ-366: the closed strip has its own width; the label is centred in it.
	if d := classOf(t, page, "details", `data-rail="s1"`); !strings.Contains(d, " w-10 ") {
		t.Errorf("rail class %q lacks a fixed strip width", d)
	}
	if sum := classOf(t, page, "summary", "justify-center"); !strings.Contains(sum, " flex ") || !strings.Contains(sum, " md:group-open:block ") {
		t.Errorf("summary class %q: the closed label is centred, the open one as before", sum)
	}
	if c := classOf(t, page, "div", `data-board-row`); !strings.Contains(c, " flex ") {
		t.Errorf("board row class %q", c)
	}
}
