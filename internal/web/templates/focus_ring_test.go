package templates

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// VAQ-202: removing the browser's outline needs a ring, a border change or
// a row that rings on focus-within in its place.
func TestFocusOutlineHasARing(t *testing.T) {
	files, _ := filepath.Glob("*.templ")
	files = append(files, "helpers.go")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			if !strings.Contains(l, "focus:outline-none") {
				continue
			}
			ok := false
			for _, want := range []string{"focus:ring", "focus-visible:ring", "focus:border"} {
				ok = ok || strings.Contains(l, want)
			}
			// The element's row: the nearest enclosing lines above.
			for j := i - 1; j >= 0 && j >= i-3 && !ok; j-- {
				ok = strings.Contains(lines[j], "focus-within:ring") || strings.Contains(lines[j], "rowFor(") || strings.Contains(lines[j], "rowOnPaper")
			}
			if !ok {
				t.Errorf("%s:%d: focus:outline-none without a ring: %s", f, i+1, strings.TrimSpace(l))
			}
		}
	}
}
