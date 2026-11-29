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

// VAQ-174: the lifecycle strip fills its git cells after the page loads,
// lays out at every width, light and dark, with no sideways scroll.
func TestE2EStripFills(t *testing.T) {
	bare := gittest.Bare(t)
	seed := gittest.Clone(t, bare)
	seed.WriteCommit("README.md", "# Readme\n", "first")
	seed.Git("push", "-q", "origin", "main")
	r := gittest.Clone(t, bare)
	r.WriteCommit("a.txt", "1\n", "One (STR-1)")
	r.Git("push", "-q", "origin", "main")
	r.WriteCommit("b.txt", "2\n", "Two (STR-1)")
	r.Tag("v0.2.0")
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "STR")
				ctx := context.Background()
				dir, main := r.Dir, "main"
				if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main, Workflow: new(true)}); err != nil {
					t.Fatal(err)
				}
				tk := f.ticket("Strip it", "", func(in *core.TicketInput) { in.Tier = "light" })
				if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "The plan.", 0); err != nil {
					t.Fatal(err)
				}
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/t/STR-1")
				p.until(`document.querySelector('[data-strip-cell="released"]').textContent.includes("v0.2.0")`)
				for cell, want := range map[string]string{
					"plan": "rev 1 · not approved", "commits": "2 commits", "merged": "main ✓ · origin not yet", "released": "v0.2.0",
				} {
					if !eval[bool](p, `document.querySelector('[data-strip-cell="`+cell+`"]').textContent.includes(`+js(want)+`)`) {
						t.Errorf("the %s cell lacks %q: %s", cell, want, eval[string](p, `document.getElementById("ticket-strip").textContent`))
					}
				}
				if got := eval[int64](p, `document.querySelectorAll('[data-strip-cell][data-stage="current"]').length`); got != 1 {
					t.Errorf("%d current stages, want 1", got)
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the page is %d px wide at %d px", sw, w)
				}
			})
		}
	}
}

// VAQ-174, VAQ-222: Go in a held Plan cell resumes the hold, and the cell
// reads "rev 1 · approved".
func TestE2EStripGoResumes(t *testing.T) {
	env := webtest.New(t)
	f := newProject(t, env, "STR")
	ctx := context.Background()
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Hold it", "", func(in *core.TicketInput) { in.Tier = "light" })
	if _, err := env.Deps.Core.SavePlan(ctx, env.Deps.Actor.ID, tk.ID, "The plan.", 0); err != nil {
		t.Fatal(err)
	}
	d, err := env.Deps.Core.AskDecision(ctx, env.Deps.Actor.ID, core.DecisionInput{
		ProjectID: f.project.ID, TicketIDs: []string{tk.ID}, Kind: core.DecisionApproval, Subject: "plan", Question: "Approve?",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Deps.Core.AnswerDecision(ctx, env.Deps.Actor.ID, d.ID, core.Answer{Option: core.ApproveLabel, Hold: true}); err != nil {
		t.Fatal(err)
	}
	p := open(t, env, 1280, 900)
	p.goTo("/t/STR-1")
	p.until(`document.querySelector('[data-strip-cell="plan"]').textContent.includes("rev 1 · approved, on hold")`)
	p.reloaded(func() { p.click(`[data-strip-cell="plan"] form[action$="/go"] button`) },
		`document.querySelector('[data-strip-cell="plan"]').textContent.includes("rev 1 · approved") && !document.querySelector('[data-strip-cell="plan"]').textContent.includes("on hold")`)
}
