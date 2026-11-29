//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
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

// VAQ-174: the head refreshes (a field saved in place, a change made
// elsewhere) and the git cells stay filled: they never fall back to "…" for
// good, and the Commits section keeps its commits.
func TestE2EStripSurvivesHeadRefresh(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a.txt", "1\n", "One (STR-1)")
	r.Tag("v0.1.0")
	env := webtest.New(t)
	f := newProject(t, env, "STR")
	ctx := context.Background()
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Strip it", "Todo")
	rec := record(t, env)
	p := open(t, env, 1280, 900)
	p.goTo("/t/STR-1")
	filled := `document.querySelector('[data-strip-cell="released"]').textContent.includes("v0.1.0") && document.querySelector('[data-strip-cell="commits"]').textContent.includes("1 commit")`
	p.until(filled)
	if n := rec.requests("GET /t/STR-1/commits"); n != 1 {
		t.Fatalf("%d commits requests for the first load, want 1", n)
	}
	// refilled is the cells filled by a request of their own that came
	// after the head swap, not the ones app.js kept across it: the
	// request has gone out and its answer has landed.
	refilled := func(n int) {
		t.Helper()
		rec.waitRequests(t, "GET /t/STR-1/commits", n)
		p.until(`!document.querySelector("#strip-git[hx-get]") && !document.querySelector("#strip-git.htmx-request") && ` + filled)
	}
	// A field saved in place answers the head again.
	n := rec.requests("GET /t/STR-1/commits")
	p.openDetails(`details[data-menu="field-status"]`)
	p.click(`details[data-menu="field-status"] button[value="` + f.status["In progress"].ID + `"]`)
	p.until(chip("status") + ` === "In progress" && ` + noMenuOpen)
	refilled(n)
	// A change made elsewhere refreshes the head through the live stream.
	n = rec.requests("GET /t/STR-1/commits")
	title := "Strip it, renamed"
	if _, err := env.Deps.Core.PatchTicket(ctx, env.Deps.Actor.ID, tk.ID, core.TicketPatch{Title: &title}, 0); err != nil {
		t.Fatal(err)
	}
	p.until(`document.querySelector("[data-title]").textContent.includes("renamed")`)
	refilled(n)
	if !eval[bool](p, `document.querySelectorAll("#commits").length === 1 && !!document.querySelector("#commits [data-diffstat]")`) {
		t.Fatal("the Commits section lost its commits")
	}
}

// The final review's minor 11: a description save answers the head out of
// band, and the git cells keep what they showed until their request
// answers (held here), as for any other head swap.
func TestE2EStripKeepsCellsThroughADescriptionSave(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a.txt", "1\n", "One (STR-1)")
	r.Tag("v0.1.0")
	env := webtest.New(t)
	f := newProject(t, env, "STR")
	ctx := context.Background()
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	f.ticket("Strip it", "Todo")
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/t/STR-1")
	filled := `document.querySelector('[data-strip-cell="released"]').textContent.includes("v0.1.0") && document.querySelector('[data-strip-cell="commits"]').textContent.includes("1 commit")`
	p.until(filled)
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.URL.Path == "/t/STR-1/commits" })
	n := p.srv.requests("GET /t/STR-1/commits")
	p.click(`[data-desc-edit]`)
	p.until(`!!document.querySelector("#ticket-desc textarea")`)
	p.typeInto(`#ticket-desc textarea`, "Described.")
	p.click(`[data-desc-form] button[type="submit"]`)
	p.until(`!document.querySelector("#ticket-desc textarea") && document.getElementById("ticket-desc").textContent.includes("Described.")`)
	p.srv.waitRequests(t, "GET /t/STR-1/commits", n)
	if !eval[bool](p, filled) {
		t.Fatalf("the cells fell back while their request was out: %s", eval[string](p, `document.getElementById("strip-git").textContent`))
	}
	release()
	p.until(`!document.querySelector("#strip-git[hx-get]") && ` + filled)
}

// The re-review's N1: a live head refresh also swaps the tab counts and
// the tabs out of band (V-R37), before the head itself. The cells keep
// what they showed right after the head swap, while their refill is held.
func TestE2EStripKeepsCellsThroughALiveRefresh(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("a.txt", "1\n", "One (STR-1)")
	r.Tag("v0.1.0")
	env := webtest.New(t)
	f := newProject(t, env, "STR")
	ctx := context.Background()
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	f.ticket("Strip it", "Todo")
	p := open(t, env, 1280, 900)
	p.srv.failWhen(func(r *http.Request) bool { return r.URL.Path == "/events/stream" })
	p.goTo("/t/STR-1")
	filled := `document.querySelector('[data-strip-cell="released"]').textContent.includes("v0.1.0") && document.querySelector('[data-strip-cell="commits"]').textContent.includes("1 commit")`
	p.until(filled)
	release := p.srv.holdWhen(t, func(r *http.Request) bool { return r.URL.Path == "/t/STR-1/commits" })
	n := p.srv.requests("GET /t/STR-1/commits")
	eval[bool](p, `(window.vqOld = document.getElementById("ticket-head"), htmx.trigger(window.vqOld, "vq:change"), true)`)
	p.until(`document.getElementById("ticket-head") !== window.vqOld`)
	if !eval[bool](p, filled) {
		t.Fatalf("the cells fell back after the head swap: %s", eval[string](p, `document.getElementById("strip-git").textContent`))
	}
	p.srv.waitRequests(t, "GET /t/STR-1/commits", n)
	if !eval[bool](p, filled) {
		t.Fatalf("the cells fell back while their request was out: %s", eval[string](p, `document.getElementById("strip-git").textContent`))
	}
	release()
	p.until(`!document.querySelector("#strip-git[hx-get]") && ` + filled)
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
