package handlers_test

import (
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

func TestCommitView(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.Write("keep.txt", "k\n")
	repo.Write("gone.txt", "g\n")
	repo.Commit("base")
	repo.Tag("v0.1.9")
	repo.Remove("gone.txt")
	repo.Write("keep.txt", "k\nmore\n")
	repo.Write("<b>.txt", "x\n")
	h := repo.Commit("Fix <i>it</i> (VAQ-1)")
	repo.Tag("v0.1.10")
	repo.Branch("side")
	repo.Checkout("side")
	off := repo.WriteCommit("side.txt", "s\n", "side only")
	repo.Checkout("main")

	// A short hash goes to the full one.
	r := c.Get("/p/VAQ/commits/" + h[:7])
	if r.Status != 302 || r.Location != "/p/VAQ/commits/"+h {
		t.Fatalf("short: %d %q", r.Status, r.Location)
	}
	rec := gittest.Record(e.Deps.Git)
	r = c.Get("/p/VAQ/commits/" + h)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, "Commit", h[:7], "3 files changed", "+2", "−1",
		`href="/p/VAQ/files/keep.txt?at=`+h+`"`, "Released in", `href="/p/VAQ/releases/v0.1.10"`,
		`href="/t/VAQ-1"`, "On", "&lt;i&gt;it&lt;/i&gt;", gittest.AuthorName)
	lacks(t, r.Body, "<i>it</i>", `href="/p/VAQ/files/gone.txt`, "Not in a release yet.")
	contains(t, r.Body, "gone.txt")
	if rec.Count("fetch") != 0 {
		t.Error("the view fetched")
	}

	// A commit on a side branch is not on main and in no release.
	r = c.Get("/p/VAQ/commits/" + off)
	contains(t, r.Body, "Not on", "Not in a release yet.", "1 file changed")

	// An unknown hash is the 404 page naming it; a non-hash runs no git.
	r = c.Get("/p/VAQ/commits/deadbee")
	if r.Status != 404 || !strings.Contains(r.Body, "No commit deadbee in the repository.") {
		t.Fatalf("unknown: %d %s", r.Status, r.Body)
	}
	rec.Reset()
	for _, bad := range []string{"zz", "main", "abc123", strings.Repeat("a", 41)} {
		if r := c.Get("/p/VAQ/commits/" + bad); r.Status != 404 || strings.Contains(r.Body, "in the repository") {
			t.Errorf("%q: %d", bad, r.Status)
		}
	}
	if n := len(rec.Calls()); n != 0 {
		t.Errorf("a refused input ran git: %v", rec.Calls())
	}
}

func TestViewsNeedARepo(t *testing.T) {
	_, c, _ := apiWorld(t)
	for _, path := range []string{"/p/VAQ/commits/deadbee", "/p/VAQ/branches/main", "/p/VAQ/releases/v1"} {
		r := c.Get(path)
		if r.Status != 409 || !strings.Contains(r.Body, "No repository set for this project.") {
			t.Errorf("%s: %d", path, r.Status)
		}
	}
}

func TestBranchView(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.Branch("run-w")
	repo.Checkout("run-w")
	repo.WriteCommit("a.txt", "1\n", "one (VAQ-1)")
	repo.WriteCommit("b.txt", "2\n", "two")
	repo.Checkout("main")
	repo.Branch("done-x")
	repo.Checkout("done-x")
	repo.WriteCommit("c.txt", "3\n", "three")
	repo.Checkout("main")
	repo.Merge("done-x", "merge")
	repo.Branch("feat/deep")

	p, err := e.Deps.R.GetProjectByKey(bg, "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	tk, _ := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: p.ID, Number: 1})
	if _, err := e.Deps.Core.CreateRun(bg, e.Deps.Actor.ID, p.ID, core.RunInput{Name: "run-w", TicketIDs: []string{tk.ID}}); err != nil {
		t.Fatal(err)
	}

	r := c.Get("/p/VAQ/branches/run-w")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, "Branch", "run-w", "2 commits not on main", "one", `href="/t/VAQ-1"`, `href="/p/VAQ/commits/`, "Run run-w →", `href="/p/VAQ/runs/run-w"`)
	lacks(t, r.Body, "Merged into")

	r = c.Get("/p/VAQ/branches/done-x")
	contains(t, r.Body, "No commits that main hasn", "Merged into main.")
	contains(t, c.Get("/p/VAQ/branches/feat/deep").Body, "No commits that main hasn")

	r = c.Get("/p/VAQ/branches/main")
	if r.Status != 200 {
		t.Fatal(r.Status)
	}
	lacks(t, r.Body, "not on main", "No commits that")

	if r := c.Get("/p/VAQ/branches/nope"); r.Status != 404 || !strings.Contains(r.Body, "No branch nope in the repository.") {
		t.Errorf("unknown: %d", r.Status)
	}
	if r := c.Get("/p/VAQ/branches/-x"); r.Status != 404 || strings.Contains(r.Body, "in the repository") {
		t.Errorf("refused: %d", r.Status)
	}

	// The run page's branch links the view.
	contains(t, c.Get("/p/VAQ/runs/run-w").Body, `href="/p/VAQ/branches/run-w"`)
}

func TestReleaseView(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	repo.Tag("v0.1.9")
	repo.WriteCommit("a.txt", "1\n", "alpha (VAQ-2)")
	repo.WriteCommit("a.txt", "2\n", "beta")
	repo.Tag("v0.1.10")

	r := c.Get("/p/VAQ/releases/v0.1.10")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, "Release", "v0.1.10", "Since", `href="/p/VAQ/releases/v0.1.9"`, "2 commits", "alpha", `href="/t/VAQ-2"`)
	r = c.Get("/p/VAQ/releases/v0.1.9")
	contains(t, r.Body, "The first release.", "1 commit")
	if r := c.Get("/p/VAQ/releases/v9"); r.Status != 404 || !strings.Contains(r.Body, "No tag v9 in the repository.") {
		t.Errorf("unknown: %d", r.Status)
	}
	if r := c.Get("/p/VAQ/releases/a..b"); r.Status != 404 || strings.Contains(r.Body, "in the repository") {
		t.Errorf("refused: %d", r.Status)
	}
}

func TestStripLinksViews(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	repo.WriteCommit("a.txt", "1\n", "one (VAQ-1)")
	repo.Tag("v0.1.9")
	newest := repo.WriteCommit("a.txt", "2\n", "two (VAQ-1)")
	repo.Tag("v0.1.10")
	frag := c.Get("/t/VAQ-1/commits").Body
	contains(t, frag, `href="/p/VAQ/commits/`+newest+`"`, `href="/p/VAQ/releases/v0.1.10"`, `href="#commits"`)
	// The section's rows link their commits.
	if n := strings.Count(frag, `href="/p/VAQ/commits/`); n < 3 {
		t.Errorf("%d commit links, want the strip's and each row's", n)
	}
}

func TestCommitsSectionBranches(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	repo.WriteCommit("a.txt", "0\n", "mention (VAQ-1)")
	for _, b := range []string{"vaq-1-slug", "run-w", "vaq-10-x"} {
		repo.Branch(b)
		repo.Checkout(b)
		repo.WriteCommit(b+".txt", "x\n", "on "+b)
		if b == "vaq-1-slug" {
			repo.WriteCommit(b+"2.txt", "x\n", "again")
		}
		repo.Checkout("main")
	}
	p, _ := e.Deps.R.GetProjectByKey(bg, "VAQ")
	tk, _ := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: p.ID, Number: 1})
	if _, err := e.Deps.Core.CreateRun(bg, e.Deps.Actor.ID, p.ID, core.RunInput{Name: "run-w", TicketIDs: []string{tk.ID}}); err != nil {
		t.Fatal(err)
	}
	frag := c.Get("/t/VAQ-1/commits").Body
	contains(t, frag, "Branch vaq-1-slug · 2 commits not on main", "Branch run-w · 1 commit not on main",
		`href="/p/VAQ/branches/vaq-1-slug"`, `href="/p/VAQ/branches/run-w"`)
	lacks(t, frag, "vaq-10-x")
}
