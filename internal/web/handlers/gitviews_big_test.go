package handlers_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// A repo with more than 1,000 tags still opens its newest release, and the
// previous tag comes from the newest-first list.
func TestReleaseViewManyTags(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	head := repo.Head()
	var packed strings.Builder
	packed.WriteString("# pack-refs with: peeled fully-peeled sorted \n")
	for i := range 1100 {
		fmt.Fprintf(&packed, "%s refs/tags/a%04d\n", head, i)
	}
	repo.Write(".git/packed-refs", packed.String())
	repo.WriteCommit("a.txt", "1\n", "alpha")
	repo.Tag("v1.0.0")
	repo.WriteCommit("a.txt", "2\n", "beta")
	repo.Tag("v1.1.0")

	r := c.Get("/p/VAQ/releases/v1.1.0")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	contains(t, r.Body, "Since", `href="/p/VAQ/releases/v1.0.0"`, "1 commit", "beta")
	contains(t, c.Get("/p/VAQ/releases/a0001").Body, "Release")
	if r := c.Get("/p/VAQ/releases/nope"); r.Status != 404 {
		t.Errorf("unknown: %d", r.Status)
	}
}

// A commit whose file list passes the output cap still shows, cut, with its
// real total.
func TestCommitViewHugeCommit(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	pad := strings.Repeat("x", 200)
	for i := range 5500 {
		repo.Write(fmt.Sprintf("d/%s-%05d.txt", pad, i), "1\n")
	}
	h := repo.Commit("import")
	r := c.Get("/p/VAQ/commits/" + h)
	if r.Status != 200 {
		t.Fatalf("%d %.300s", r.Status, r.Body)
	}
	contains(t, r.Body, "5500 files changed", "Showing the first 300 files.", "+5500")
}

// At the 200 cap the count says so.
func TestBranchCountsPastTheCap(t *testing.T) {
	_, c, _, repo := gitWorld(t)
	repo.Branch("vaq-1-long")
	repo.Checkout("vaq-1-long")
	for i := range 201 {
		repo.Commit(fmt.Sprintf("c%d", i))
	}
	repo.Checkout("main")
	r := c.Get("/p/VAQ/branches/vaq-1-long")
	contains(t, r.Body, "200+ commits not on main", "Showing the newest 200.")
	contains(t, c.Get("/t/VAQ-1/commits").Body, "Branch vaq-1-long · 200+ commits not on main")
}

// The unmerged run's branch is listed first, so the cap of five never drops it.
func TestRunBranchListedFirst(t *testing.T) {
	e, c, _, repo := gitWorld(t)
	for i := range 6 {
		repo.Branch(fmt.Sprintf("vaq-1-b%d", i))
	}
	repo.Branch("zrun")
	p, _ := e.Deps.R.GetProjectByKey(bg, "VAQ")
	tk, _ := e.Deps.R.GetTicketByNumber(bg, gen.GetTicketByNumberParams{ProjectID: p.ID, Number: 1})
	if _, err := e.Deps.Core.CreateRun(bg, e.Deps.Actor.ID, p.ID, core.RunInput{Name: "run-z", Branch: "zrun", TicketIDs: []string{tk.ID}}); err != nil {
		t.Fatal(err)
	}
	frag := c.Get("/t/VAQ-1/commits").Body
	i, j := strings.Index(frag, "Branch zrun"), strings.Index(frag, "Branch vaq-1-b0")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("zrun at %d, b0 at %d", i, j)
	}
	if n := strings.Count(frag, "Branch "); n != 5 {
		t.Errorf("%d branch lines, want 5", n)
	}
}
