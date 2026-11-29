package templates

import (
	"context"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/db/gen"
)

// A listing cut short (MaxDocs, or the output cap) says so under the
// files, and a whole one doesn't.
func TestDocsPageShowingTheFirst(t *testing.T) {
	render := func(more bool) string {
		var b strings.Builder
		v := DocsView{
			Project: gen.Project{Key: "VAQ", Name: "Vaquero"},
			Groups:  []DocGroup{{Files: []DocFile{{Name: "a.md", Path: "a.md", URL: "/p/VAQ/files/a.md"}}}},
			More:    more,
			Max:     2000,
		}
		if err := DocsPage(v).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	page := render(true)
	i, j := strings.Index(page, `href="/p/VAQ/files/a.md"`), strings.Index(page, "Showing the first 2000.")
	if i < 0 || j < i {
		t.Fatalf("no note under the files: %d %d", i, j)
	}
	if strings.Contains(render(false), "Showing the first") {
		t.Fatal("a whole listing says it was cut short")
	}
}
