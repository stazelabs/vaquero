package core_test

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/runs"
)

// repos is each test core's repo (gitOn).
var (
	reposMu sync.Mutex
	repos   = map[*core.Core]*gittest.R{}
)

// gitOn gives c git and VAQ a repo with one commit on main, once per core;
// git never runs while the writer's one connection is in a transaction.
func gitOn(t *testing.T, c *core.Core, f fixture) *gittest.R {
	t.Helper()
	reposMu.Lock()
	r := repos[c]
	reposMu.Unlock()
	if r != nil {
		return r
	}
	c.Git = gitread.New()
	c.Git.Wrap(func(next gitread.RunFunc) gitread.RunFunc {
		return func(ctx context.Context, dir string, args []string, env []string, limit int) ([]byte, error) {
			if n := c.DB.Stats().InUse; n != 0 {
				t.Errorf("git %v ran with %d writer connection(s) in use", args, n)
			}
			return next(ctx, dir, args, env, limit)
		}
	})
	r = gittest.Repo(t)
	r.WriteCommit("a.md", "a\n", "first")
	dir := r.Dir
	if _, err := c.UpdateProject(bg, f.Owner.ID, f.Project.ID, core.ProjectPatch{RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	reposMu.Lock()
	repos[c] = r
	reposMu.Unlock()
	t.Cleanup(func() { reposMu.Lock(); delete(repos, c); reposMu.Unlock() })
	return r
}

// branchOn makes branch in VAQ's repo with one commit past main, unless it
// is there already, and returns its head.
func branchOn(t *testing.T, c *core.Core, f fixture, branch string) string {
	t.Helper()
	r := gitOn(t, c, f)
	if _, err := r.Try("rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		return r.Rev(branch)
	}
	r.Branch(branch)
	h := r.WriteCommit(branch+".md", branch+"\n", "work on "+branch)
	r.Checkout("main")
	return h
}

// runFor makes a run of VAQ with tickets, on a branch of its name in VAQ's
// repo.
func runFor(t *testing.T, c *core.Core, f fixture, name string, tickets ...string) gen.Run {
	t.Helper()
	branchOn(t, c, f, name)
	r, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: name, TicketIDs: tickets})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// commitOn adds a commit to branch and returns it.
func commitOn(t *testing.T, r *gittest.R, branch, msg string) string {
	t.Helper()
	r.Checkout(branch)
	h := r.WriteCommit(strings.ReplaceAll(msg, " ", "-")+".md", msg+"\n", msg)
	r.Checkout("main")
	return h
}

// mergeIntoMain merges branch into main and returns main's head.
func mergeIntoMain(t *testing.T, r *gittest.R, branch string) string {
	t.Helper()
	r.Checkout("main")
	return r.Merge(branch, "Merge "+branch)
}

func decisionPayload(t *testing.T, c *core.Core) core.DecisionPayload {
	t.Helper()
	var raw string
	if err := c.DB.QueryRow(`SELECT payload FROM events ORDER BY seq DESC LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var p core.DecisionPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func statusCategory(t *testing.T, c *core.Core, ticketID string) string {
	t.Helper()
	var cat string
	if err := c.DB.QueryRow(`SELECT s.category FROM tickets t JOIN statuses s ON s.id = t.status_id WHERE t.id = ?`, ticketID).Scan(&cat); err != nil {
		t.Fatal(err)
	}
	return cat
}

// newTicketIn makes a ticket of VAQ in the first status of category.
func newTicketIn(t *testing.T, c *core.Core, f fixture, title, category string) gen.Ticket {
	t.Helper()
	tk, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: title, StatusID: statusOf(t, f, category).ID})
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func mergeInput(f fixture, run string, tickets ...string) core.DecisionInput {
	return core.DecisionInput{ProjectID: f.Project.ID, TicketIDs: tickets, RunID: run, Kind: core.DecisionApproval, Subject: "merge", Question: "Merge " + run + "?"}
}

// W-R4, W-R13, W-R15: a merge approval pins the branch head and moves the
// run's backlog, todo and in-progress tickets to In review in its
// decision.asked event; an Approve after the branch moved is refused and
// writes nothing.
func TestMergeApprovalPinsHead(t *testing.T) {
	c, d, f := newFixture(t)
	r := gitOn(t, c, f)
	tip := branchOn(t, c, f, "run-w")
	done := newTicketIn(t, c, f, "Done already", "done")
	review := newTicketIn(t, c, f, "In review already", "in_review")
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID, f.T2.ID, done.ID, review.ID}})
	if err != nil {
		t.Fatal(err)
	}
	// T2 back to Todo: a todo ticket in the run moves too.
	if _, err := c.MoveTicket(bg, f.Owner.ID, f.T2.ID, statusOf(t, f, "todo").ID, "", ""); err != nil {
		t.Fatal(err)
	}
	m, err := c.AskDecision(bg, f.Owner.ID, mergeInput(f, "Run-W"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Head != tip || m.RunID.String != "run-w" {
		t.Fatalf("head %q run %q, want %s run-w", m.Head, m.RunID.String, tip)
	}
	p := decisionPayload(t, c)
	if lastKind(t, c) != core.EvDecisionAsked || len(p.Moved) != 2 {
		t.Fatalf("%s %+v", lastKind(t, c), p)
	}
	for _, mv := range p.Moved {
		if mv.ToStatus != statusOf(t, f, "in_review").Name || mv.TicketID != f.T1.ID && mv.TicketID != f.T2.ID {
			t.Fatalf("moved %+v", mv)
		}
	}
	for id, want := range map[string]string{f.T1.ID: "in_review", f.T2.ID: "in_review", done.ID: "done", review.ID: "in_review"} {
		if got := statusCategory(t, c, id); got != want {
			t.Errorf("%s in %s, want %s", id, got, want)
		}
	}
	// Named with none given: the run's tickets that aren't done.
	ids, _ := d.RQ.ListDecisionTicketIDs(bg, m.ID)
	if want := []string{f.T1.ID, f.T2.ID, review.ID}; !sameSet(ids, want) {
		t.Fatalf("tickets %v, want %v", ids, want)
	}

	// The branch moves: Approve is refused, nothing written.
	commitOn(t, r, "run-w", "one more")
	snap := snapshot(t, d)
	_, err = c.AnswerDecision(bg, f.Owner.ID, m.ID, core.Answer{Option: "Approve"})
	fieldErr(t, err, "answer", "run-w's branch moved since this was asked; ask again.")
	_, err = c.AnswerDecision(bg, f.Owner.ID, m.ID, core.Answer{Text: "approve"})
	fieldErr(t, err, "text", "Choose Approve.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused Approve wrote")
	}
	// Request changes isn't checked.
	if _, err := c.AnswerDecision(bg, f.Owner.ID, m.ID, core.Answer{Option: "Request changes"}); err != nil {
		t.Fatal(err)
	}
	// Asking again pins the new head; Approve then goes through.
	again, err := c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-w"))
	if err != nil || again.Head != r.Rev("run-w") {
		t.Fatalf("%q %v", again.Head, err)
	}
	if len(decisionPayload(t, c).Moved) != 0 {
		t.Fatal("asking again moved tickets already in review")
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, again.ID, core.Answer{Option: "Approve"}); err != nil {
		t.Fatal(err)
	}
	_ = w

	// Git missing at Approve: refused, never passed (Review focus 7).
	third, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-x"})
	if err != nil {
		t.Fatal(err)
	}
	branchOn(t, c, f, third.Branch)
	mx, err := c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-x"))
	if err != nil {
		t.Fatal(err)
	}
	keep := c.Git
	c.Git = nil
	_, err = c.AnswerDecision(bg, f.Owner.ID, mx.ID, core.Answer{Option: "Approve"})
	fieldErr(t, err, "answer", "Can't check run-x's branch: git isn't installed.")
	// Its branch gone: moved.
	c.Git = keep
	r.Git("branch", "-D", "run-x")
	_, err = c.AnswerDecision(bg, f.Owner.ID, mx.ID, core.Answer{Option: "Approve"})
	fieldErr(t, err, "answer", "run-x's branch moved since this was asked; ask again.")

	// No repo, and a gone branch, refuse the ask.
	o, err := c.CreateRun(bg, f.Owner.ID, f.Other.ID, core.RunInput{Name: "run-o"})
	if err != nil {
		t.Fatal(err)
	}
	_ = o
	snap = snapshot(t, d)
	_, err = c.AskDecision(bg, f.Owner.ID, core.DecisionInput{ProjectID: f.Other.ID, RunID: "run-o", Kind: core.DecisionApproval, Subject: "merge", Question: "Merge?"})
	fieldErr(t, err, "run", "Can't read run-o's branch: no repository is set for this project.")
	_, err = c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-x"))
	fieldErr(t, err, "run", "Can't read run-x's branch: there's no branch run-x in the repo.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused ask wrote")
	}
}

// W-R28: only the Approve option approves; typing "approve" on an
// approval, plan, merge or release, is refused and writes nothing, and other
// typed text is taken as before.
func TestTypedApproveRefused(t *testing.T) {
	c, d, f := newFixture(t)
	runFor(t, c, f, "run-w", f.T1.ID)
	m, err := c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-w"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.AskDecision(bg, f.Owner.ID, core.DecisionInput{ProjectID: f.Project.ID, TicketIDs: []string{f.T2.ID}, Kind: core.DecisionApproval, Subject: "plan", Question: "Plan?"})
	if err != nil {
		t.Fatal(err)
	}
	snap := snapshot(t, d)
	for _, id := range []string{m.ID, p.ID} {
		for _, typed := range []string{"approve", " APPROVE ", "Approve"} {
			_, err := c.AnswerDecision(bg, f.Owner.ID, id, core.Answer{Text: typed})
			fieldErr(t, err, "text", "Choose Approve.")
		}
	}
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a typed approve wrote")
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, p.ID, core.Answer{Text: "Approve it after lunch"}); err != nil {
		t.Fatal(err)
	}
	if got := decisionRow(t, c, p.ID); got.Answer != "Approve it after lunch" {
		t.Fatalf("%q", got.Answer)
	}
	// A question's typed "approve" is just text.
	q, err := c.AskDecision(bg, f.Owner.ID, core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionQuestion, Question: "Which?"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Text: "approve"}); err != nil {
		t.Fatal(err)
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// W-R15: what a merge approval must name.
func TestMergeApprovalRefusals(t *testing.T) {
	c, d, f := newFixture(t)
	branchOn(t, c, f, "run-w")
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	snap := snapshot(t, d)
	_, err = c.AskDecision(bg, f.Owner.ID, mergeInput(f, ""))
	fieldErr(t, err, "run", "Name the run to merge.")
	in := mergeInput(f, "run-w")
	in.Runs = []string{"run-w"}
	_, err = c.AskDecision(bg, f.Owner.ID, in)
	fieldErr(t, err, "runs", "A merge approval names one run.")
	_, err = c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-w", f.T2.ID))
	fieldErr(t, err, "tickets", "VAQ-2 isn't in run-w.")
	_, err = c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-nope"))
	fieldErr(t, err, "run", "There's no run called run-nope in VAQ.")
	tagged := mergeInput(f, "run-w")
	tagged.Tag = "v1"
	_, err = c.AskDecision(bg, f.Owner.ID, tagged)
	fieldErr(t, err, "tag", "Only a release approval has a tag.")
	q := core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionQuestion, Question: "Which?", Runs: []string{"run-w"}}
	_, err = c.AskDecision(bg, f.Owner.ID, q)
	fieldErr(t, err, "runs", "Only a release approval names runs.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused ask wrote")
	}
	merge(t, c, w.ID)
	snap = snapshot(t, d)
	_, err = c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-w"))
	fieldErr(t, err, "run", "run-w is merged already.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused ask wrote")
	}
	// A question's run is lower-cased too, so it lists under the run
	// (Review focus 2).
	q = core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionQuestion, Question: "Which?", RunID: " Run-W "}
	qd, err := c.AskDecision(bg, f.Owner.ID, q)
	if err != nil || qd.RunID.String != "run-w" {
		t.Fatalf("%q %v", qd.RunID.String, err)
	}
}

// W-R34: a merge approval covers all of its run's open tickets. A list
// that isn't exactly those (some of them, or a done one too) is refused and
// writes nothing; the open ones in any order, or none, ask.
func TestMergeAskCoversOpenTickets(t *testing.T) {
	c, d, f := newFixture(t)
	branchOn(t, c, f, "run-w")
	done := newTicketIn(t, c, f, "Finished", "done")
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID, f.T2.ID, done.ID}}); err != nil {
		t.Fatal(err)
	}
	const all = "A merge approval covers all of run-w's open tickets; leave the tickets out."
	snap := snapshot(t, d)
	_, err := c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-w", f.T1.ID))
	fieldErr(t, err, "tickets", all)
	_, err = c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-w", f.T1.ID, f.T2.ID, done.ID))
	fieldErr(t, err, "tickets", all)
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused ask wrote")
	}
	m, err := c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-w", f.T2.ID, f.T1.ID))
	if err != nil {
		t.Fatal(err)
	}
	ids, err := gen.New(c.DB).ListDecisionTicketIDs(bg, m.ID)
	if err != nil || !sameSet(ids, []string{f.T1.ID, f.T2.ID}) {
		t.Fatalf("%v %v", ids, err)
	}
}

// approveMerge asks and approves a merge of run and returns the head.
func approveMerge(t *testing.T, c *core.Core, f fixture, run string) gen.Decision {
	t.Helper()
	m := askMerge(t, c, f, run)
	a, err := c.AnswerDecision(bg, f.Owner.ID, m.ID, core.Answer{Option: "Approve"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// loadRun is run's view with git.
func loadRun(t *testing.T, c *core.Core, f fixture, name string) runs.View {
	t.Helper()
	q := gen.New(c.DB)
	p, err := q.GetProject(bg, f.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	r, err := core.ResolveRun(bg, q, f.Project.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := runs.Load(bg, q, runs.NewGit(c.Git), p, []gen.Run{r}, true)
	if err != nil || len(vs) != 1 {
		t.Fatalf("%v %v", vs, err)
	}
	return vs[0]
}

// Review focus 1: a force-push after Approve. The approved head never
// reaches main; the run stays In review with a note, the sweep follows
// nothing, and asking again pins the new head.
func TestForcePushAfterApprove(t *testing.T) {
	c, d, f := newFixture(t)
	r := gitOn(t, c, f)
	branchOn(t, c, f, "run-w")
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}}); err != nil {
		t.Fatal(err)
	}
	a := approveMerge(t, c, f, "run-w")
	if v := loadRun(t, c, f, "run-w"); v.State != runs.InReview || v.Note != "Approved at "+runs.Short(a.Head)+"; not in main yet." {
		t.Fatalf("%s %q", v.State, v.Note)
	}
	// Rewrite the branch and merge the new head.
	r.Checkout("run-w")
	r.Git("reset", "-q", "--hard", "main")
	newHead := r.WriteCommit("rewritten.md", "x\n", "rewritten")
	mergeIntoMain(t, r, "run-w")

	v := loadRun(t, c, f, "run-w")
	want := "Approved at " + runs.Short(a.Head) + "; not in main yet. The approved commit " + runs.Short(a.Head) + " isn't on run-w any more."
	if v.State != runs.InReview || v.Note != want || v.GitProblem != "" {
		t.Fatalf("%s %q %q", v.State, v.Note, v.GitProblem)
	}
	before := eventCount(t, d)
	if n, err := c.FollowRuns(bg); n != 0 || err != nil || eventCount(t, d) != before {
		t.Fatalf("followed %d %v", n, err)
	}
	again, err := c.AskDecision(bg, f.Owner.ID, mergeInput(f, "run-w"))
	if err != nil || again.Head != newHead {
		t.Fatalf("%q %v, want %s", again.Head, err, newHead)
	}
}

// A force-pushed approved head that git has since pruned is a fact of that
// run alone: it reads In review with its note, the project's other runs
// still read their state, and the sweep follows them.
func TestPrunedApprovedHead(t *testing.T) {
	c, _, f := newFixture(t)
	r := gitOn(t, c, f)
	runFor(t, c, f, "run-a", f.T1.ID)
	runFor(t, c, f, "run-b", f.T2.ID)
	a := approveMerge(t, c, f, "run-a")
	approveMerge(t, c, f, "run-b")
	r.Checkout("run-a")
	r.Git("reset", "-q", "--hard", "main")
	r.WriteCommit("rewritten.md", "x\n", "rewritten")
	r.Checkout("main")
	mergeIntoMain(t, r, "run-b")
	r.Git("reflog", "expire", "--expire=now", "--all")
	r.Git("gc", "-q", "--prune=now")
	if _, err := r.Try("cat-file", "-e", a.Head); err == nil {
		t.Fatal("the approved commit wasn't pruned; the test proves nothing")
	}
	va := loadRun(t, c, f, "run-a")
	want := "Approved at " + runs.Short(a.Head) + "; not in main yet. The approved commit " + runs.Short(a.Head) + " isn't on run-a any more."
	if va.State != runs.InReview || va.GitProblem != "" || va.Note != want {
		t.Fatalf("run-a: %s %q %q", va.State, va.GitProblem, va.Note)
	}
	if vb := loadRun(t, c, f, "run-b"); vb.State != runs.Merged || vb.GitProblem != "" {
		t.Fatalf("run-b: %s %q", vb.State, vb.GitProblem)
	}
	if n, err := c.FollowRuns(bg); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	// The pruned commit's answer is kept like any other: once one look and
	// one tick have read it, the next ones run no merge-base for it.
	c.RunGit = runs.NewGit(c.Git)
	q := gen.New(c.DB)
	p, _ := q.GetProject(bg, f.Project.ID)
	ra, _ := core.ResolveRun(bg, q, f.Project.ID, "run-a")
	look := func() {
		t.Helper()
		if _, err := runs.Load(bg, q, c.RunGit, p, []gen.Run{ra}, true); err != nil {
			t.Fatal(err)
		}
		if n, err := c.FollowRuns(bg); n != 0 || err != nil {
			t.Fatalf("%d %v", n, err)
		}
	}
	look()
	rec := gittest.Record(c.Git)
	look()
	if n := rec.Count("merge-base"); n != 0 {
		t.Fatalf("%d merge-base calls for a pruned head already read", n)
	}
}

// W-R16, Review focus 3: a release approval names its tag and merged runs
// of its own project, and pins each run's merged head.
func TestReleaseAsk(t *testing.T) {
	c, d, f := newFixture(t)
	r := gitOn(t, c, f)
	branchOn(t, c, f, "run-v")
	branchOn(t, c, f, "run-w")
	branchOn(t, c, f, "run-q")
	for _, n := range []string{"run-v", "run-w", "run-q"} {
		if _, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Other.ID, core.RunInput{Name: "run-o"}); err != nil {
		t.Fatal(err)
	}
	// run-v merged and followed; run-w approved and in main, not yet
	// followed; run-q approved and not in main.
	v := approveMerge(t, c, f, "run-v")
	mergeIntoMain(t, r, "run-v")
	if n, err := c.FollowRuns(bg); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	w := approveMerge(t, c, f, "run-w")
	mergeIntoMain(t, r, "run-w")
	approveMerge(t, c, f, "run-q")

	rel := func(tag string, runNames ...string) core.DecisionInput {
		return core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionApproval, Subject: "release", Question: "Release " + tag + "?", Tag: tag, Runs: runNames}
	}
	snap := snapshot(t, d)
	_, err := c.AskDecision(bg, f.Owner.ID, rel("", "run-v"))
	fieldErr(t, err, "tag", "Give the version tag, such as v0.1.11.")
	_, err = c.AskDecision(bg, f.Owner.ID, rel("v..1", "run-v"))
	fieldErr(t, err, "tag", "Give the version tag, such as v0.1.11.")
	_, err = c.AskDecision(bg, f.Owner.ID, rel("v0.1.11"))
	fieldErr(t, err, "runs", "Name the runs this release covers.")
	_, err = c.AskDecision(bg, f.Owner.ID, rel("v0.1.11", "run-v", "run-q"))
	fieldErr(t, err, "runs", "run-q isn't merged.")
	_, err = c.AskDecision(bg, f.Owner.ID, rel("v0.1.11", "run-v", "run-o"))
	fieldErr(t, err, "runs", "There's no run called run-o in VAQ.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused ask wrote")
	}
	got, err := c.AskDecision(bg, f.Owner.ID, rel("v0.1.11", "Run-V", "run-w", "run-v"))
	if err != nil || got.Tag != "v0.1.11" || got.RunID.Valid {
		t.Fatalf("%+v %v", got, err)
	}
	rows, err := d.RQ.ListReleaseRuns(bg, []string{got.ID})
	if err != nil || len(rows) != 2 || rows[0].Name != "run-v" || rows[0].Head != v.Head || rows[1].Name != "run-w" || rows[1].Head != w.Head {
		t.Fatalf("%+v %v", rows, err)
	}
	// Released once approved and tagged at or after the heads; a tag
	// before the merge reads Merged.
	if _, err := c.AnswerDecision(bg, f.Owner.ID, got.ID, core.Answer{Option: "Approve"}); err != nil {
		t.Fatal(err)
	}
	r.Git("tag", "-a", "v0.1.11", "-m", "v0.1.11", "main~1") // before run-w's merge
	if s := loadRun(t, c, f, "run-w").State; s != runs.Merged {
		t.Fatalf("run-w %s with a tag before its merge", s)
	}
	if s := loadRun(t, c, f, "run-v").State; s != runs.Released {
		t.Fatalf("run-v %s", s)
	}
}
