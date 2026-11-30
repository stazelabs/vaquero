package handlers_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/templates"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// markMerged records a merge on the run the way the sweep does, for a page
// that only reads merged_head.
func markMerged(t *testing.T, e *webtest.Env, name string) {
	t.Helper()
	if _, err := e.DB.W.Exec(`UPDATE runs SET merged_head = 'abc1234' WHERE name = ?`, name); err != nil {
		t.Fatal(err)
	}
}

func runIndex(t *testing.T, body, want string) int {
	t.Helper()
	i := strings.Index(body, want)
	if i < 0 {
		t.Fatalf("page lacks %q", want)
	}
	return i
}

// W-R19: no runs, the empty state; the sidebar and bar always show Runs.
func TestRunsListEmpty(t *testing.T) {
	_, c, _ := apiWorld(t)
	r := c.Get("/p/VAQ/runs")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, "No runs yet.", "Runs come from the work prompt.")
	lacks(t, r.Body, "data-runs-merged")
}

// W-R19, Review focus 5: 60 runs, 50 merged: open first, merged folded;
// the state fragment costs at most two for-each-ref, no merge-base for a
// run that needs none, one per unseen pair, and none the second time.
func TestRunsList(t *testing.T) {
	e, c, tok, _ := runsWorld(t)
	owner := e.Deps.Actor.ID
	p := mustProject(t, e)
	for i := range 60 {
		if _, err := e.Deps.Core.CreateRun(bg, owner, p.ID, core.RunInput{Name: fmt.Sprintf("r%02d", i), Branch: fmt.Sprintf("r%02d", i)}); err != nil {
			t.Fatal(err)
		}
		if i >= 10 {
			markMerged(t, e, fmt.Sprintf("r%02d", i))
		}
	}
	// run-m is approved at its branch head, not in main: one merge-base.
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-m", "tickets": []string{"VAQ-1"}}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var dec api.Decision
	r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": "run-m", "question": "Merge run-m?"})
	decode(t, r.Body, &dec)
	if r := c.API("POST", "/api/v1/decisions/"+dec.ID+"/answer", tok, map[string]any{"option": "Approve", "move_on": true}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	page := c.Get("/p/VAQ/runs")
	if page.Status != 200 {
		t.Fatalf("%d", page.Status)
	}
	b := page.Body
	fold := runIndex(t, b, "data-runs-merged")
	for _, open := range []string{"run-m", "r00", "r09"} {
		if i := runIndex(t, b, `data-run-row="`+open+`"`); i > fold {
			t.Errorf("open run %s is after the merged fold", open)
		}
	}
	for _, merged := range []string{"r10", "r59"} {
		if i := runIndex(t, b, `data-run-row="`+merged+`"`); i < fold {
			t.Errorf("merged run %s is before the fold", merged)
		}
	}
	contains(t, b, "50 merged", `id="run-state-run-m"`, `hx-get="/p/VAQ/runs-state"`, `hx-trigger="load, vq:runs-swapped from:body"`)
	lacks(t, b, "Showing the newest 200.")

	rec := gittest.Record(e.Deps.Git)
	f := c.Get("/p/VAQ/runs-state")
	if f.Status != 200 {
		t.Fatalf("%d %s", f.Status, f.Body)
	}
	contains(t, f.Body, `id="run-state-run-m"`, `hx-swap-oob="true"`, "In review", `id="run-state-r59"`, "Merged")
	if n := rec.Count("for-each-ref"); n > 2 {
		t.Errorf("%d for-each-ref, want at most 2", n)
	}
	if n := rec.Count("merge-base"); n != 1 {
		t.Errorf("%d merge-base, want 1 for the one pair", n)
	}
	rec2 := gittest.Record(e.Deps.Git)
	c.Get("/p/VAQ/runs-state")
	for _, call := range rec2.Calls() {
		switch sub := gitread.Subcommand(call); sub {
		case "for-each-ref", "rev-parse", "remote", "config":
		default:
			t.Errorf("a second load ran git %s", sub)
		}
	}
}

// Pages run no git; only the fragments do.
func TestRunsPageRunsNoGit(t *testing.T) {
	e, c, tok, _ := runsWorld(t)
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-w", "tickets": []string{"VAQ-1"}}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	rec := gittest.Record(e.Deps.Git)
	for _, path := range []string{"/p/VAQ/runs", "/p/VAQ/runs/run-w"} {
		if r := c.Get(path); r.Status != 200 {
			t.Fatalf("%s: %d", path, r.Status)
		}
	}
	if n := len(rec.Calls()); n != 0 {
		t.Fatalf("the pages ran %d git commands: %v", n, rec.Calls())
	}
	for _, path := range []string{"/p/VAQ/runs-state", "/p/VAQ/runs/run-w/git"} {
		if r := c.Get(path); r.Status != 200 {
			t.Fatalf("%s: %d", path, r.Status)
		}
	}
	if len(rec.Calls()) == 0 {
		t.Fatal("the fragments ran no git")
	}
}

// W-R20, W-R8, VAQ-182: the sections of a run's page.
func TestRunPage(t *testing.T) {
	e, c, tok, repo := runsWorld(t)
	p := mustProject(t, e)
	owner := e.Deps.Actor.ID
	t2 := ticket(t, e, p, core.TicketInput{Title: "Second", Tier: "heavy"})
	t1, _, err := e.Deps.Core.ResolveTicket(bg, e.Deps.R, core.TicketKey{Project: "VAQ", Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	ticket(t, e, p, core.TicketInput{Title: "Third"})
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-m", "tickets": []string{"VAQ-1", "VAQ-2", "VAQ-3"}}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Models: VAQ-1 worked by the standard tier's model, VAQ-2 (heavy) by
	// another, VAQ-3 not at all.
	std := core.DefaultTierMap().Model("claude", "standard")
	for _, w := range []struct {
		id, model string
	}{{t1.ID, std}, {t2.ID, "claude-sonnet-5-5"}} {
		ctx := core.WithOrigin(bg, core.Origin{Model: w.model})
		if _, err := e.Deps.Core.AddComment(ctx, owner, w.id, "worked"); err != nil {
			t.Fatal(err)
		}
	}
	// The work log: entries on two tickets interleaved, three in a row on
	// VAQ-2 by one author.
	agent, err := e.Deps.Core.EnsureAgent(bg, owner, "builder")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct{ id, body string }{
		{t1.ID, "first on one"}, {t2.ID, "two a"}, {t2.ID, "two b"}, {t2.ID, "two c"}, {t1.ID, "last on one"},
	} {
		if _, err := e.Deps.Core.AddWorkLog(bg, agent.ID, w.id, w.body); err != nil {
			t.Fatal(err)
		}
	}
	// A live session on the branch.
	a2, err := e.Deps.Core.EnsureAgent(bg, owner, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Core.StartSession(bg, a2.ID, core.SessionInput{RepoRoot: repo.Dir, Branch: "run-m", Worktree: repo.Dir + "/wt"}); err != nil {
		t.Fatal(err)
	}
	// An open merge approval.
	var dec api.Decision
	r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": "run-m", "question": "Merge run-m?"})
	decode(t, r.Body, &dec)
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	page := c.Get("/p/VAQ/runs/run-m")
	if page.Status != 200 {
		t.Fatalf("%d %s", page.Status, page.Body)
	}
	b := page.Body
	contains(t, b, "run-m", `href="/t/VAQ-1"`, `href="/t/VAQ-2"`, "Second", "Merge run-m?", `data-decision`, "Work log",
		"claude", `data-run-session="claude"`, "planned heavy; worked by claude-sonnet-5-5", "model not reported", `hx-get="/p/VAQ/runs/run-m/git"`)
	// The matching model has no note; the heavy ticket's has one.
	if n := strings.Count(b, "planned "); n != 1 {
		t.Errorf("%d model notes, want 1", n)
	}
	if n := strings.Count(b, "model not reported"); n != 1 {
		t.Errorf("%d not-reported notes, want 1", n)
	}
	// The work log: newest first; the three entries on VAQ-2 are one line
	// with a count, opened on demand.
	if i, j := runIndex(t, b, "last on one"), runIndex(t, b, "first on one"); i > j {
		t.Error("work log is not newest first")
	}
	contains(t, b, "3 entries", `data-work-group`)
	if n := strings.Count(b, "data-work-group"); n != 3 {
		t.Errorf("%d work groups, want 3", n)
	}

	f := c.Get("/p/VAQ/runs/run-m/git")
	if f.Status != 200 {
		t.Fatalf("%d %s", f.Status, f.Body)
	}
	contains(t, f.Body, `id="run-head"`, `id="run-commits"`, `hx-swap-oob="true"`, "In review", "work on run-m")
	_ = dec
}

// Review focus 4: no repo, no error page; the problem in the state's place.
func TestRunPageNoRepo(t *testing.T) {
	e, c, tok := apiWorld(t)
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-w", "tickets": []string{"VAQ-1"}}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	_ = e
	for _, path := range []string{"/p/VAQ/runs/run-w", "/p/VAQ/runs"} {
		r := c.Get(path)
		if r.Status != 200 {
			t.Fatalf("%s %d %s", path, r.Status, r.Body)
		}
		contains(t, r.Body, "Can&#39;t check the branch: no repository is set for this project.", "run-w")
		lacks(t, r.Body, `hx-trigger="load"`)
	}
	contains(t, c.Get("/p/VAQ/runs/run-w").Body, "Board work")
}

func TestRunNameRedirect(t *testing.T) {
	_, c, tok := apiWorld(t)
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-w"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r := c.Get("/p/VAQ/runs/Run-W")
	if r.Status != http.StatusMovedPermanently || r.Header.Get("Location") != "/p/VAQ/runs/run-w" {
		t.Fatalf("%d %q", r.Status, r.Header.Get("Location"))
	}
	// An unknown run goes to the runs list with a toast (handlers.md: a
	// missing entity is never a 404); its htmx fragment reloads the page.
	for _, path := range []string{"/p/VAQ/runs/nope", "/p/VAQ/runs/Nope/git"} {
		r := c.Get(path)
		if r.Status != http.StatusSeeOther || r.Header.Get("Location") != "/p/VAQ/runs" {
			t.Fatalf("%s: %d %q", path, r.Status, r.Header.Get("Location"))
		}
		contains(t, c.Follow(r).Body, "No run nope in VAQ.")
	}
	hx := c.GetHX("/p/VAQ/runs/nope/git")
	if hx.Status != http.StatusOK || hx.Header.Get("HX-Refresh") != "true" {
		t.Fatalf("htmx fragment: %d %q", hx.Status, hx.Header.Get("HX-Refresh"))
	}
}

// W-R19: Runs sits between List and Docs, marked on its pages.
func TestSidebarRuns(t *testing.T) {
	_, c, tok := apiWorld(t)
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-w"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	for _, path := range []string{"/p/VAQ/runs", "/p/VAQ/runs/run-w"} {
		side := sidebar(t, c.Get(path).Body)
		var views []string
		for _, m := range navViewRe.FindAllStringSubmatch(side, -1) {
			views = append(views, m[1])
		}
		if strings.Join(views, " ") != "focus board list runs docs live" {
			t.Fatalf("%s: views %v", path, views)
		}
		if v := markedViews(side); len(v) != 1 || v[0] != "runs" {
			t.Fatalf("%s: marked %v, want runs", path, v)
		}
		contains(t, side, `href="/p/VAQ/runs" data-nav-view="runs"`)
	}
	contains(t, c.Get("/p/VAQ/board").Body, `href="/p/VAQ/runs"`)
}

// W-R20: unmerged, the branch's commits past main; merged, the tickets'
// commits on main; a branch with nothing says so.
func TestRunPageCommits(t *testing.T) {
	e, c, tok, repo := runsWorld(t)
	for _, n := range []string{"run-m", "run-x"} {
		if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": n}); r.Status != 201 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	contains(t, c.Get("/p/VAQ/runs/run-m/git").Body, "work on run-m")
	contains(t, c.Get("/p/VAQ/runs/run-x/git").Body, "No commits on run-x past main.")

	repo.WriteCommit("b.md", "b", "shipped (VAQ-1)")
	if r := c.API("PATCH", "/api/v1/projects/VAQ/runs/run-m", tok, map[string]any{"add": []string{"VAQ-1"}}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	markMerged(t, e, "run-m")
	b := c.Get("/p/VAQ/runs/run-m/git").Body
	contains(t, b, "shipped (VAQ-1)", "Merged")
	lacks(t, b, "work on run-m")
}

// A run called git is reachable: no run name collides with a route.
func TestRunNamedGit(t *testing.T) {
	_, c, tok, _ := runsWorld(t)
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "git"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r := c.Get("/p/VAQ/runs/git")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, `data-run-head`, `hx-get="/p/VAQ/runs/git/git"`)
	if f := c.Get("/p/VAQ/runs/git/git"); f.Status != 200 {
		t.Fatalf("fragment %d", f.Status)
	}
}

// A live refresh of the list keeps each chip at its state, never "…", and
// still asks for git; the full page starts at "…".
func TestRunsListRefreshKeepsState(t *testing.T) {
	_, c, tok, _ := runsWorld(t)
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": "run-m"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, c.Get("/p/VAQ/runs").Body, "…")
	b := c.GetHX("/p/VAQ/runs").Body
	lacks(t, b, "…")
	contains(t, b, "Working", `hx-get="/p/VAQ/runs-state"`, `hx-sync="this:replace"`)
}

// VAQ-262: the runs-state request sits on the page outside #runs, so a
// refresh of #runs never re-creates it and hx-sync can cancel the one in
// flight.
func TestRunsStateOutsideRuns(t *testing.T) {
	_, c, tok, _ := runsWorld(t)
	makeRun(t, c, tok, "run-m")
	b := c.Get("/p/VAQ/runs").Body
	if n := strings.Count(b, "data-runs-state"); n != 1 {
		t.Fatalf("%d data-runs-state on the page, want 1", n)
	}
	contains(t, b, `hx-trigger="load, vq:runs-swapped from:body"`)
	v := templates.RunsView{Project: gen.Project{Key: "VAQ"}, Open: []templates.RunRow{{Name: "run-m", State: "…"}}, Fetch: true}
	var frag bytes.Buffer
	if err := templates.RunsPart(v).Render(context.Background(), &frag); err != nil {
		t.Fatal(err)
	}
	contains(t, frag.String(), `id="runs"`)
	lacks(t, frag.String(), "data-runs-state")
}
