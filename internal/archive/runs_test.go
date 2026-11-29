package archive_test

import (
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

// VAQ-137: a merged run's merged_head, its merge approval's head, a release
// approval's tag and its release_runs, made through core on a real repo,
// load back as exported.
func TestRunsGitRoundTrip(t *testing.T) {
	d, store := seeded(t)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	c := core.New(d.W, func() time.Time { return now })
	c.Git = gitread.New()
	owner, err := c.EnsureOwner(bg)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Q.GetProjectByKey(bg, "VAQ")
	if err != nil {
		t.Fatal(err)
	}
	r := gittest.Repo(t)
	r.WriteCommit("a.md", "a\n", "first")
	r.Branch("run-g")
	r.WriteCommit("g.md", "g\n", "work")
	r.Checkout("main")
	dir := r.Dir
	if _, err := c.UpdateProject(bg, owner.ID, p.ID, core.ProjectPatch{RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	run, err := c.CreateRun(bg, owner.ID, p.ID, core.RunInput{Name: "run-g"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.AskDecision(bg, owner.ID, core.DecisionInput{ProjectID: p.ID, RunID: "run-g", Kind: core.DecisionApproval, Subject: "merge", Question: "Merge run-g?"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerDecision(bg, owner.ID, m.ID, core.Answer{Option: "Approve"}); err != nil {
		t.Fatal(err)
	}
	r.Merge("run-g", "Merge run-g")
	if n, err := c.FollowRuns(bg); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	rel, err := c.AskDecision(bg, owner.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionApproval, Subject: "release", Question: "Release v9.0.0?", Tag: "v9.0.0", Runs: []string{"run-g"}})
	if err != nil {
		t.Fatal(err)
	}
	db, err := load(t, export(t, d, store))
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for q, args := range map[string][]any{
		`SELECT count(*) FROM runs WHERE id = ? AND merged_head = ?`:                          {run.ID, m.Head},
		`SELECT count(*) FROM decisions WHERE id = ? AND head = ? AND run_id = 'run-g'`:       {m.ID, m.Head},
		`SELECT count(*) FROM decisions WHERE id = ? AND tag = 'v9.0.0'`:                      {rel.ID},
		`SELECT count(*) FROM release_runs WHERE decision_id = ? AND run_id = ? AND head = ?`: {rel.ID, run.ID, m.Head},
	} {
		if err := db.R.QueryRow(q, args...).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d %v", q, n, err)
		}
	}
}

// VAQ-137: runs and their tickets are exported after tickets and load
// back, the removed run gone, and the decisions naming run-1 still name it.
func TestRunsRoundTrip(t *testing.T) {
	d, store := seeded(t)
	b := export(t, d, store)
	tbl := tables(t, unpack(t, b)[0].data)
	if n, m := len(tbl["runs"]), len(tbl["run_tickets"]); n != 1 || m != 2 {
		t.Fatalf("exported %d runs and %d run tickets, want 1 and 2", n, m)
	}
	if _, ok := tbl["release_runs"]; !ok {
		t.Fatal("release_runs not exported")
	}
	db, err := load(t, b)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.R.QueryRow(`SELECT count(*) FROM run_tickets rt JOIN runs r ON r.id = rt.run_id
		WHERE r.name = 'run-1' AND r.branch = 'run-1' AND r.merged_head = ''`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("%d run tickets loaded, %v", n, err)
	}
	if err := db.R.QueryRow(`SELECT count(*) FROM decisions WHERE run_id = 'run-1'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d decisions naming run-1, %v", n, err)
	}
}
