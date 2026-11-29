package handlers_test

import (
	"strconv"
	"testing"

	"github.com/stazelabs/vaquero/internal/api"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/web/webtest"
)

// makeRun makes run name over VAQ-1 through the API.
func makeRun(t *testing.T, c *webtest.Client, tok, name string) {
	t.Helper()
	if r := c.API("POST", "/api/v1/projects/VAQ/runs", tok, map[string]any{"name": name, "tickets": []string{"VAQ-1"}}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

// W-R21: an unmerged run's name marks its tickets' cards and rows; a merged
// run's doesn't.
func TestCardRunMark(t *testing.T) {
	e, c, tok, _ := runsWorld(t)
	makeRun(t, c, tok, "run-m")
	for _, path := range []string{"/p/VAQ/board", "/p/VAQ/list"} {
		contains(t, c.Get(path).Body, `data-run="run-m"`)
	}
	markMerged(t, e, "run-m")
	for _, path := range []string{"/p/VAQ/board", "/p/VAQ/list", "/p/VAQ"} {
		lacks(t, c.Get(path).Body, `data-run=`)
	}
}

// W-R21: Focus groups a run's in-flight tickets under its header.
func TestFocusRunGroup(t *testing.T) {
	_, c, tok, _ := runsWorld(t)
	makeRun(t, c, tok, "run-m")
	body := c.Get("/p/VAQ").Body
	contains(t, body, `data-run-group="run-m"`, "run-m · ", "1 ticket", `href="/p/VAQ/runs/run-m"`)
}

// W-R21: the strip's Run cell. The page draws it without the repo; the
// commits request fills it; a merged run reads from the database alone.
func TestStripRunCell(t *testing.T) {
	e, c, tok, repo := runsWorld(t)
	makeRun(t, c, tok, "run-m")
	repo.WriteCommit("x.txt", "x", "main work (VAQ-2)")

	rec := gittest.Record(e.Deps.Git)
	page := c.Get("/t/VAQ-1").Body
	contains(t, stripOf(t, page), `data-strip-cell="run"`, "run-m · …", `href="/p/VAQ/runs/run-m"`)
	if n := len(rec.Calls()); n != 0 {
		t.Fatalf("the page ran %d commands", n)
	}
	// No run, no cell.
	lacks(t, c.Get("/t/VAQ-2").Body, `data-strip-cell="run"`)

	frag := c.Get("/t/VAQ-1/commits").Body
	contains(t, frag, `id="strip-run"`, "run-m · 1 commit")
	lacks(t, frag, "run-m · …")
	before := rec.Count("log")
	contains(t, c.Get("/t/VAQ-1/commits").Body, "run-m · 1 commit")
	if rec.Count("log") != before {
		t.Error("an unchanged branch read its log again")
	}
	// The branch moves: the count follows.
	repo.Checkout("run-m")
	repo.WriteCommit("y.txt", "y", "more")
	repo.Checkout("main")
	contains(t, c.Get("/t/VAQ-1/commits").Body, "run-m · 2 commits")

	markMerged(t, e, "run-m")
	contains(t, stripOf(t, c.Get("/t/VAQ-1").Body), "run-m · merged")
	contains(t, c.Get("/t/VAQ-1/commits").Body, "run-m · merged")
}

// The strip's count stops at 100 and says so: "100+ commits" past it.
func TestStripRunCellCapped(t *testing.T) {
	_, c, tok, repo := runsWorld(t)
	makeRun(t, c, tok, "run-m")
	repo.Checkout("run-m")
	for i := range 100 {
		repo.WriteCommit("n.txt", strconv.Itoa(i), "step "+strconv.Itoa(i))
	}
	repo.Checkout("main")
	body := c.Get("/t/VAQ-1/commits").Body
	contains(t, body, "run-m · 100+ commits")
}

// W-R21: a merge approval's card names the run and its pinned head.
func TestInboxMergeCardNamesRun(t *testing.T) {
	_, c, tok, repo := runsWorld(t)
	makeRun(t, c, tok, "run-m")
	var dec api.Decision
	r := c.API("POST", "/api/v1/decisions", tok, map[string]any{"project": "VAQ", "kind": "approval", "subject": "merge", "run": "run-m", "question": "Merge run-m?"})
	decode(t, r.Body, &dec)
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	short := repo.Rev("run-m")[:7]
	body := c.Get("/inbox").Body
	contains(t, body, `data-run-line`, `href="/p/VAQ/runs/run-m"`, "run-m · at "+short)
}
