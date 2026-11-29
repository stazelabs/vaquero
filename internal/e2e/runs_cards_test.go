//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// W-R21: the run on a card, Focus's run group and the strip's Run cell,
// which fills after the page, at every width and both themes.
func TestE2ERunOnCards(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("README.md", "# Readme\n", "first")
	r.Branch("run-long")
	r.WriteCommit("a.md", "a", "work on the run (RUN-1)")
	r.Checkout("main")
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "RUN")
				ctx := context.Background()
				dir, main := r.Dir, "main"
				if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
					t.Fatal(err)
				}
				tk := f.ticket("A ticket with a rather long title that has to be cut somewhere on a phone", "")
				name := "run-with-a-name-that-is-quite-long-for-x"
				if _, err := env.Deps.Core.CreateRun(ctx, env.Deps.Actor.ID, f.project.ID, core.RunInput{Name: name, Branch: "run-long", TicketIDs: []string{tk.ID}}); err != nil {
					t.Fatal(err)
				}
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/p/RUN/board")
				if !eval[bool](p, `document.querySelector("[data-card] [data-run]") !== null`) {
					t.Error("the card has no run mark")
				}
				p.goTo("/p/RUN")
				if !eval[bool](p, `document.querySelector("[data-run-group]") !== null`) {
					t.Error("Focus has no run group")
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("Focus is %d px wide at %d px", sw, w)
				}
				p.goTo("/t/RUN-1")
				p.until(`document.querySelector('[data-strip-cell="run"] a') !== null && document.querySelector('[data-strip-cell="run"]').textContent.includes("1 commit")`)
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the ticket page is %d px wide at %d px", sw, w)
				}
			})
		}
	}
}
