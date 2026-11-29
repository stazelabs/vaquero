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

// VAQ-226: from a ticket's Commits section to a commit, then to its
// release, and to a branch; long names wrap and nothing scrolls the page
// sideways at 375 px, light and dark.
func TestE2EGitViews(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("README.md", "# r\n", "start")
	long := "A_subject_with_no_spaces_at_all_that_has_to_wrap_somewhere_on_a_phone_" + strings.Repeat("x", 60)
	r.WriteCommit("docs/a-long-directory-name/and-a-very-long-file-name-that-goes-on-and-on.md", "x\n", long+" (GIT-1)")
	r.Tag("v0.1.0")
	r.Branch("git-1-slug-" + strings.Repeat("long-", 12))
	r.Checkout("git-1-slug-" + strings.Repeat("long-", 12))
	r.WriteCommit("side.txt", "s\n", "side work (GIT-1)")
	r.Checkout("main")
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "GIT")
				ctx := context.Background()
				dir, main := r.Dir, "main"
				if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
					t.Fatal(err)
				}
				if _, err := env.Deps.Core.CreateTicket(ctx, env.Deps.Actor.ID, f.project.ID, core.TicketInput{Title: "Views"}); err != nil {
					t.Fatal(err)
				}
				p := open(t, env, w, 900)
				p.scheme(scheme)
				wide := func(what string) {
					t.Helper()
					if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
						t.Errorf("%s is %d px wide at %d px", what, sw, w)
					}
				}

				p.goTo("/t/GIT-1#references")
				p.until(`document.querySelector("#commits [data-commit-branches] a") !== null`)
				wide("the ticket page")
				p.reloaded(func() { p.click(`#commits [data-commit-row] a[href^="/p/GIT/commits/"]`) }, `document.querySelector("[data-commit]") !== null`)
				wide("the commit view")
				if !eval[bool](p, `document.querySelector("[data-commit-release] a[href='/p/GIT/releases/v0.1.0']") !== null`) {
					t.Error("the commit doesn't link its release")
				}
				p.reloaded(func() { p.click(`[data-commit-release] a`) }, `document.querySelector("[data-release]") !== null`)
				wide("the release view")
				p.goTo("/p/GIT/branches/git-1-slug-" + strings.Repeat("long-", 12))
				p.until(`document.querySelector("[data-branch-count]") !== null`)
				wide("the branch view")
			})
		}
	}
}
