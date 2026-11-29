//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// VAQ-175: the Docs page opens from the sidebar, lists the Markdown files
// on main by folder, and each opens the file view; `g d` goes there too.
// Nothing scrolls the page sideways at 375 px.
func TestE2EDocsPage(t *testing.T) {
	r := gittest.Repo(t)
	r.Write("README.md", "# Readme\n")
	r.Write("docs/"+strings.Repeat("long-name-", 12)+".md", "# Long\n")
	r.Write("docs/design.md", "# Design\n\nWords.\n")
	r.Commit("docs")
	for _, w := range []int64{375, 1280} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			env := webtest.New(t)
			f := newProject(t, env, "DOC")
			dir, main := r.Dir, "main"
			if _, err := env.Deps.Core.UpdateProject(context.Background(), env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
				t.Fatal(err)
			}
			p := open(t, env, w, 900)
			p.goTo("/p/DOC/board")
			if w < 768 {
				p.click(`[data-menu-button]`)
				p.until(`document.getElementById("vq-sidebar").dataset.open !== undefined`)
			}
			p.reloaded(func() { p.click(`#vq-sidebar [data-nav-view="docs"]`) }, `document.querySelector("[data-docs]") !== null`)
			if got := eval[int64](p, `document.querySelectorAll("[data-docs-group]").length`); got != 2 {
				t.Fatalf("%d groups, want 2", got)
			}
			if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
				t.Errorf("Docs is %d px wide at %d px", sw, w)
			}
			p.reloaded(func() { p.click(`[data-docs] a[href="/p/DOC/files/docs/design.md"]`) }, `document.querySelector("[data-file-body]") !== null`)
			if !eval[bool](p, `document.querySelector("[data-file-body] h1") !== null`) {
				t.Error("the file isn't shown")
			}
			// g d from a project view.
			p.goTo("/p/DOC/board")
			p.reloaded(func() { p.key("g"); p.key("d") }, `document.querySelector("[data-docs]") !== null`)
		})
	}
}
