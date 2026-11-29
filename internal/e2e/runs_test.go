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

// VAQ-137: the runs list fills its states once the page has loaded, a run
// opens, `g r` goes to the list, and nothing scrolls sideways at 375 px, in
// either colour scheme.
func TestE2ERuns(t *testing.T) {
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
				run, err := env.Deps.Core.CreateRun(ctx, env.Deps.Actor.ID, f.project.ID, core.RunInput{Name: name, Branch: "run-long", TicketIDs: []string{tk.ID}})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := env.Deps.Core.AddWorkLog(ctx, env.Deps.Actor.ID, tk.ID, "Traced it."); err != nil {
					t.Fatal(err)
				}
				_ = run
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/p/RUN/board")
				if w < 768 {
					p.click(`[data-menu-button]`)
					p.until(`document.getElementById("vq-sidebar").dataset.open !== undefined`)
				}
				p.reloaded(func() { p.click(`#vq-sidebar [data-nav-view="runs"]`) }, `document.querySelector("[data-runs]") !== null`)
				// The state fills after load.
				p.until(`document.querySelector("[data-run-state]") !== null && document.querySelector("[data-run-state]").textContent.trim() !== "…"`)
				if got := eval[string](p, `document.querySelector("[data-run-state]").textContent.trim()`); got != "In review" && got != "Working" {
					t.Errorf("state %q", got)
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the list is %d px wide at %d px", sw, w)
				}
				p.reloaded(func() { p.click(`[data-run-row] a`) }, `document.querySelector("[data-run-head]") !== null`)
				p.until(`document.querySelector("#run-commits li") !== null`)
				if !eval[bool](p, `document.body.textContent.includes("work on the run")`) {
					t.Error("the branch's commit isn't shown")
				}
				if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
					t.Errorf("the run page is %d px wide at %d px", sw, w)
				}
				// g r from a project view.
				p.goTo("/p/RUN/board")
				p.reloaded(func() { p.key("g"); p.key("r") }, `document.querySelector("[data-runs]") !== null`)
			})
		}
	}
}

// A live refresh of the runs list keeps every chip at its state (never "…"
// again) and the merged fold open; the run page keeps an opened work log
// fold open.
func TestE2ERunsLiveRefresh(t *testing.T) {
	r := gittest.Repo(t)
	r.WriteCommit("README.md", "# Readme\n", "first")
	env := webtest.New(t)
	f := newProject(t, env, "RUN")
	ctx := context.Background()
	dir, main := r.Dir, "main"
	if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{RepoPath: &dir, MainBranch: &main}); err != nil {
		t.Fatal(err)
	}
	tk := f.ticket("Work", "")
	for _, n := range []string{"run-a", "run-b"} {
		in := core.RunInput{Name: n}
		if n == "run-a" {
			in.TicketIDs = []string{tk.ID}
		}
		if _, err := env.Deps.Core.CreateRun(ctx, env.Deps.Actor.ID, f.project.ID, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := env.Deps.Core.CreateRun(ctx, env.Deps.Actor.ID, f.project.ID, core.RunInput{Name: "run-old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.DB.W.Exec(`UPDATE runs SET merged_head = 'abc1234' WHERE name = 'run-old'`); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"one", "two"} {
		if _, err := env.Deps.Core.AddWorkLog(ctx, env.Deps.Actor.ID, tk.ID, body); err != nil {
			t.Fatal(err)
		}
	}
	const watch = `window.sawDots = false;
		new MutationObserver(function () {
			document.querySelectorAll("[data-run-state]").forEach(function (c) {
				if (c.textContent.trim() === "…") { window.sawDots = true; }
			});
		}).observe(document.body, {childList: true, subtree: true, characterData: true});
		true`
	const refresh = `(function () {
		var el = document.querySelector("%s");
		el.dataset.old = "1";
		window.htmx.trigger(el, "vq:change");
		return true;
	})()`
	p := open(t, env, 1280, 900)
	p.goTo("/p/RUN/runs")
	p.until(`document.querySelectorAll("[data-run-state]").length === 3 && ![...document.querySelectorAll("[data-run-state]")].some(function (c) { return c.textContent.trim() === "…"; })`)
	p.click(`[data-runs-merged] summary`)
	p.until(`document.querySelector("[data-runs-merged]").open`)
	eval[bool](p, watch)
	eval[bool](p, fmt.Sprintf(refresh, "[data-runs]"))
	p.until(`document.querySelector("[data-runs]") !== null && document.querySelector("[data-runs]").dataset.old === undefined`)
	p.until(`window.htmx !== undefined`)
	if eval[bool](p, `window.sawDots`) {
		t.Error("a chip read … during the live refresh")
	}
	if !eval[bool](p, `document.querySelector("[data-runs-merged]").open`) {
		t.Error("the merged fold closed")
	}

	p.goTo("/p/RUN/runs/run-a")
	p.click(`[data-work-group] summary`)
	p.until(`document.querySelector("details[data-work-group]").open`)
	eval[bool](p, `(function () {
		var el = document.querySelector("#run-work");
		el.dataset.old = "1";
		window.htmx.trigger(el, "vq:change");
		return true;
	})()`)
	p.until(`document.querySelector("#run-work").dataset.old === undefined`)
	if !eval[bool](p, `document.querySelector("details[data-work-group]").open`) {
		t.Error("the work log fold closed")
	}
}

// VAQ-105: the Runs page's Audits section is visible with the workflow on,
// fits at every width in both colour schemes, shows a record made while the
// page is open without a reload, and History → opens Activity with the Runs
// and audits group chosen.
func TestE2ERunsAudits(t *testing.T) {
	for _, w := range []int64{375, 640, 768, 1280} {
		for _, scheme := range []string{"light", "dark"} {
			t.Run(fmt.Sprintf("%d-%s", w, scheme), func(t *testing.T) {
				env := webtest.New(t)
				f := newProject(t, env, "RUN")
				ctx := context.Background()
				on := true
				if _, err := env.Deps.Core.UpdateProject(ctx, env.Deps.Actor.ID, f.project.ID, core.ProjectPatch{Workflow: &on}); err != nil {
					t.Fatal(err)
				}
				f.ticket("A ticket with a rather long title that has to be cut somewhere on a phone", "")
				p := open(t, env, w, 900)
				p.scheme(scheme)
				p.goTo("/p/RUN/runs")
				p.until(`document.querySelector("[data-audits]") !== null && document.querySelectorAll("[data-audit]").length === 4`)
				fits := func(when string) {
					t.Helper()
					if !eval[bool](p, `(function () { var a = document.querySelector("[data-audits]"); return a.scrollWidth <= a.clientWidth; })()`) {
						t.Errorf("%s: an audit row overflows at %d px", when, w)
					}
					if sw := eval[int64](p, `document.documentElement.scrollWidth`); sw > w {
						t.Errorf("%s: the page is %d px wide at %d px", when, sw, w)
					}
				}
				fits("never run")
				if n := eval[int64](p, `document.querySelectorAll("[data-audit]").length`); n != 4 {
					t.Errorf("%d rows", n)
				}

				// A record made while the page is open appears on its own.
				if _, err := env.Deps.Core.RecordAudit(ctx, env.Deps.Actor.ID, f.project.ID, core.AuditInput{Kind: "hygiene", Commit: "a1b2c3d4e5f6", Tickets: []string{"RUN-1"}}); err != nil {
					t.Fatal(err)
				}
				p.until(`document.querySelector('[data-audit="hygiene"]').textContent.includes("Last ran")`)
				if !eval[bool](p, `document.querySelector('[data-audit="hygiene"]').textContent.includes("a1b2c3d") && document.querySelector('[data-audit="hygiene"]').textContent.includes("1 ticket")`) {
					t.Error("the row lacks its commit or ticket count")
				}
				fits("recorded")

				p.reloaded(func() { p.click(`[data-audits] a[href$="activity?kind=runs"]`) }, `location.pathname === "/p/RUN/activity" && location.search.indexOf("kind=runs") >= 0`)
				if !eval[bool](p, `!!document.querySelector('a[aria-label="Remove filter Runs and audits"]')`) {
					t.Error("Activity doesn't show the Runs and audits group chosen")
				}
			})
		}
	}
}
