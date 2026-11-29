package core_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/runs"
)

func init() {
	// FollowRuns needs a run whose approved head is in main: a repo, a
	// run, its approval and the merge, each an event of its own.
	opSetup["FollowRuns"] = func(t *testing.T, c *core.Core, f *fixture) {
		t.Helper()
		r := gitOn(t, c, *f)
		branchOn(t, c, *f, "run-w")
		run, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
		if err != nil {
			t.Fatal(err)
		}
		f.Run = run
		approveMerge(t, c, *f, "run-w")
		mergeIntoMain(t, r, "run-w")
	}
	lateFail["FollowRuns"] = func(c *core.Core, f fixture, snap func()) error {
		snap()
		_, err := c.FollowRuns(bg)
		return err
	}
	ops = append(ops, coreOp{"FollowRuns",
		func(c *core.Core, f fixture) error {
			n, err := c.FollowRuns(bg)
			if err == nil && n != 1 {
				return context.Canceled
			}
			return err
		},
		func(c *core.Core, f fixture) error {
			ctx, cancel := context.WithCancel(bg)
			cancel()
			_, err := c.FollowRuns(ctx)
			return err
		}})
}

// W-R14, Review focus 6: once a run's approved head is in main the sweep
// records it once, in one run.merged event that moves its tickets to Done
// (cancelled and done ones stay); a ticket moved back out of Done after
// stays; without git nothing is followed.
func TestFollowRuns(t *testing.T) {
	c, d, f := newFixture(t)
	r := gitOn(t, c, f)
	branchOn(t, c, f, "run-w")
	cancelled := newTicketIn(t, c, f, "Dropped", "cancelled")
	done := newTicketIn(t, c, f, "Finished", "done")
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID, f.T2.ID, cancelled.ID, done.ID}})
	if err != nil {
		t.Fatal(err)
	}
	a := approveMerge(t, c, f, "run-w")
	// Approved, not in main: nothing yet.
	if n, err := c.FollowRuns(bg); n != 0 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	mergeIntoMain(t, r, "run-w")

	// Git missing: the candidate waits.
	keep := c.Git
	c.Git = nil
	before := eventCount(t, d)
	if n, err := c.FollowRuns(bg); n != 0 || err != nil || eventCount(t, d) != before {
		t.Fatalf("followed without git: %d %v", n, err)
	}
	c.Git = keep

	if n, err := c.FollowRuns(bg); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if eventCount(t, d) != before+1 || lastKind(t, c) != core.EvRunMerged {
		t.Fatal(lastKind(t, c))
	}
	var by string
	if err := c.DB.QueryRow(`SELECT actor_id FROM events ORDER BY seq DESC LIMIT 1`).Scan(&by); err != nil || by != f.Owner.ID {
		t.Fatalf("by %q %v", by, err)
	}
	p := runPayload(t, c)
	if p.RunID != w.ID || p.Name != "run-w" || p.Head != a.Head || !equalIDs(p.TicketIDs, f.T1.ID, f.T2.ID, cancelled.ID, done.ID) || len(p.Moved) != 2 {
		t.Fatalf("payload %+v", p)
	}
	for id, want := range map[string]string{f.T1.ID: "done", f.T2.ID: "done", cancelled.ID: "cancelled", done.ID: "done"} {
		if got := statusCategory(t, c, id); got != want {
			t.Errorf("%s in %s, want %s", id, got, want)
		}
	}
	got, err := gen.New(c.DB).GetRun(bg, w.ID)
	if err != nil || got.MergedHead != a.Head {
		t.Fatalf("merged_head %q %v", got.MergedHead, err)
	}
	// Twice: one event only. A ticket moved back stays.
	if _, err := c.MoveTicket(bg, f.Owner.ID, f.T1.ID, statusOf(t, f, "in_progress").ID, "", ""); err != nil {
		t.Fatal(err)
	}
	before = eventCount(t, d)
	if n, err := c.FollowRuns(bg); n != 0 || err != nil || eventCount(t, d) != before {
		t.Fatalf("followed again: %d %v", n, err)
	}
	if statusCategory(t, c, f.T1.ID) != "in_progress" {
		t.Fatal("the ticket moved back was moved again")
	}
	// Merged now from the database alone.
	q := gen.New(c.DB)
	proj, _ := q.GetProject(bg, f.Project.ID)
	vs, err := runs.Load(bg, q, nil, proj, []gen.Run{got}, false)
	if err != nil || vs[0].State != runs.Merged {
		t.Fatalf("%v %v", vs, err)
	}
}

// W-R28: a merge approval answered Approve and held is not followed until
// the owner's Go: no run.merged and no ticket moved, even with its head in
// main; the run reads approved, on hold, and a release can't name it. Go
// lets the next sweep follow it.
func TestFollowRunsWaitsForGo(t *testing.T) {
	c, d, f := newFixture(t)
	if _, err := c.UpdateProject(bg, f.Owner.ID, f.Project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	r := gitOn(t, c, f)
	runFor(t, c, f, "run-w", f.T1.ID)
	m := askMerge(t, c, f, "run-w")
	if _, err := c.AnswerDecision(bg, f.Owner.ID, m.ID, core.Answer{Option: "Approve", Hold: true}); err != nil {
		t.Fatal(err)
	}
	mergeIntoMain(t, r, "run-w")
	before := eventCount(t, d)
	if n, err := c.FollowRuns(bg); n != 0 || err != nil || eventCount(t, d) != before {
		t.Fatalf("followed a held approval: %d %v", n, err)
	}
	if statusCategory(t, c, f.T1.ID) != "in_review" {
		t.Fatal("a held approval's ticket moved")
	}
	v := loadRun(t, c, f, "run-w")
	if v.State != runs.InReview || v.Note != "Approved at "+runs.Short(m.Head)+"; on hold until Go." {
		t.Fatalf("%s %q", v.State, v.Note)
	}
	_, err := c.AskDecision(bg, f.Owner.ID, core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionApproval, Subject: "release", Question: "Release?", Tag: "v1", Runs: []string{"run-w"}})
	fieldErr(t, err, "runs", "run-w isn't merged.")
	if _, err := c.GoDecision(bg, f.Owner.ID, m.ID, core.Answer{}); err != nil {
		t.Fatal(err)
	}
	if n, err := c.FollowRuns(bg); n != 1 || err != nil {
		t.Fatalf("after Go: %d %v", n, err)
	}
	if statusCategory(t, c, f.T1.ID) != "done" {
		t.Fatal("Go didn't let the run follow")
	}
}

// Vaquero never merges, tags or pushes: asking, answering, following and
// loading runs read only (rev-parse, merge-base, for-each-ref, and Open's
// remote get-url).
func TestRunsNeverWriteGit(t *testing.T) {
	c, _, f := newFixture(t)
	r := gitOn(t, c, f)
	branchOn(t, c, f, "run-w")
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}}); err != nil {
		t.Fatal(err)
	}
	rec := gittest.Record(c.Git)
	a := approveMerge(t, c, f, "run-w")
	mergeIntoMain(t, r, "run-w")
	if n, err := c.FollowRuns(bg); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	r.Tag("v1")
	if _, err := c.AskDecision(bg, f.Owner.ID, core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionApproval, Subject: "release", Question: "Release v1?", Tag: "v1", Runs: []string{"run-w"}}); err != nil {
		t.Fatal(err)
	}
	_ = a
	loadRun(t, c, f, "run-w")
	if len(rec.Calls()) == 0 {
		t.Fatal("no git ran; the test proves nothing")
	}
	for _, call := range rec.Calls() {
		sub := gitread.Subcommand(call)
		i := slices.Index(call, sub)
		// Each in its read form alone: rev-parse (Open's work-tree check
		// and BranchHead's verify), merge-base only asking ancestry,
		// for-each-ref only listing with a format; never fetch.
		switch {
		case sub == "rev-parse":
		case sub == "merge-base" && slices.Contains(call, "--is-ancestor"):
		case sub == "for-each-ref" && len(call) > i+1 && strings.HasPrefix(call[i+1], "--format="):
		case sub == "remote" && len(call) > i+1 && call[i+1] == "get-url":
		case sub == "config" && slices.Contains(call, "--get-regexp"): // the promisor read under an old git
		default:
			t.Errorf("git %v", call[i:])
		}
	}
}

// W-R32: an unheld Approve with a head not yet followed holds the run as an
// open merge approval does: no ticket added or removed, no branch change and
// no removal, nothing written. Follow the run moves only the tickets the
// approval named, even when another ticket joined the run since. Once
// followed, the run is merged and stays.
func TestApprovedRunHeldUntilFollowed(t *testing.T) {
	c, d, f := newFixture(t)
	r := gitOn(t, c, f)
	w := runFor(t, c, f, "run-w", f.T1.ID)
	branchOn(t, c, f, "other")
	approveMerge(t, c, f, "run-w")
	snap := snapshot(t, d)
	const held = "run-w's merge is approved; it can't change until the merge is in main."
	_, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{f.T2.ID}})
	fieldErr(t, err, "tickets", held)
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Remove: []string{f.T1.ID}})
	fieldErr(t, err, "tickets", held)
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Branch: new("other")})
	fieldErr(t, err, "branch", held)
	fieldErr(t, c.RemoveRun(bg, f.Owner.ID, w.ID), "name", held)
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused change wrote")
	}
	// A ticket that joined after the ask anyway (no core path does this
	// now) isn't the approval's, so the merge doesn't move it.
	if _, err := c.DB.Exec(`INSERT INTO run_tickets (run_id, ticket_id, position, added_at) VALUES (?, ?, 2, '2026-11-29T00:00:00Z')`, w.ID, f.T2.ID); err != nil {
		t.Fatal(err)
	}
	before := statusCategory(t, c, f.T2.ID)
	mergeIntoMain(t, r, "run-w")
	if n, err := c.FollowRuns(bg); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if statusCategory(t, c, f.T1.ID) != "done" {
		t.Fatal("the approval's ticket didn't move")
	}
	if got := statusCategory(t, c, f.T2.ID); got != before {
		t.Fatalf("a ticket the approval didn't name moved to %s", got)
	}
	if p := runPayload(t, c); len(p.Moved) != 1 || p.Moved[0].TicketID != f.T1.ID {
		t.Fatalf("moved %+v", p.Moved)
	}
	late := newTicketIn(t, c, f, "Late", "todo")
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{late.ID}})
	fieldErr(t, err, "tickets", "run-w is merged; make a new run.")
}

// W-R32: only an Approve holds the run; after Request changes it changes
// again.
func TestRequestChangesFreesRun(t *testing.T) {
	c, _, f := newFixture(t)
	w := runFor(t, c, f, "run-w", f.T1.ID)
	m := askMerge(t, c, f, "run-w")
	if _, err := c.AnswerDecision(bg, f.Owner.ID, m.ID, core.Answer{Option: "Request changes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{f.T2.ID}}); err != nil {
		t.Fatal(err)
	}
}

const approvedHold = "run-w's merge is approved; it can't change until the merge is in main."

// approvedRunW is run-w over one new todo ticket, its merge approved
// (held when hold), with the run and a second ticket to try adding.
func approvedRunW(t *testing.T, c *core.Core, f fixture, hold bool) (gen.Run, gen.Ticket) {
	t.Helper()
	w := runFor(t, c, f, "run-w", newTicketIn(t, c, f, "Work", "todo").ID)
	m := askMerge(t, c, f, "run-w")
	if _, err := c.AnswerDecision(bg, f.Owner.ID, m.ID, core.Answer{Option: "Approve", Hold: hold}); err != nil {
		t.Fatal(err)
	}
	return w, newTicketIn(t, c, f, "Other", "todo")
}

// W-R35: the hold covers a held Approve too, and lasts while the approved
// head is still on the run's branch, a commit on top included.
func TestApprovedHoldWhileHeadOnBranch(t *testing.T) {
	c, _, f := newFixture(t)
	if _, err := c.UpdateProject(bg, f.Owner.ID, f.Project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	r := gitOn(t, c, f)
	w, other := approvedRunW(t, c, f, true)
	_, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{other.ID}})
	fieldErr(t, err, "tickets", approvedHold)
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Branch: new("run-w-2")})
	fieldErr(t, err, "branch", approvedHold)
	fieldErr(t, c.RemoveRun(bg, f.Owner.ID, w.ID), "name", approvedHold)
	commitOn(t, r, "run-w", "more work")
	fieldErr(t, c.RemoveRun(bg, f.Owner.ID, w.ID), "name", approvedHold)
}

// W-R35: a squash merge with the branch deleted lifts the hold (the sweep
// can never follow it), so the run can be removed.
func TestApprovedHoldLiftsWhenBranchGone(t *testing.T) {
	c, _, f := newFixture(t)
	r := gitOn(t, c, f)
	w, other := approvedRunW(t, c, f, false)
	r.Checkout("main")
	r.Git("merge", "-q", "--squash", "run-w")
	r.Commit("Squash run-w")
	r.Git("branch", "-D", "run-w")
	if _, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{other.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveRun(bg, f.Owner.ID, w.ID); err != nil {
		t.Fatal(err)
	}
}

// W-R36: an approved head already in main holds the run with its branch
// deleted, held or not, until Follow the run records it: then it reads
// merged (after Go, for a held one).
func TestApprovedHoldStaysWhenHeadInMain(t *testing.T) {
	for _, held := range []bool{false, true} {
		c, _, f := newFixture(t)
		if _, err := c.UpdateProject(bg, f.Owner.ID, f.Project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
			t.Fatal(err)
		}
		r := gitOn(t, c, f)
		w, other := approvedRunW(t, c, f, held)
		mergeIntoMain(t, r, "run-w")
		r.Git("branch", "-D", "run-w")
		_, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{other.ID}})
		fieldErr(t, err, "tickets", approvedHold)
		fieldErr(t, c.RemoveRun(bg, f.Owner.ID, w.ID), "name", approvedHold)
		if held {
			if n, err := c.FollowRuns(bg); n != 0 || err != nil {
				t.Fatalf("followed a held approval: %d %v", n, err)
			}
			fieldErr(t, c.RemoveRun(bg, f.Owner.ID, w.ID), "name", approvedHold)
			var id string
			if err := c.DB.QueryRow(`SELECT id FROM decisions WHERE run_id = 'run-w' AND state = 'answered'`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if _, err := c.GoDecision(bg, f.Owner.ID, id, core.Answer{}); err != nil {
				t.Fatal(err)
			}
		}
		if n, err := c.FollowRuns(bg); n != 1 || err != nil {
			t.Fatalf("held %v: %d %v", held, n, err)
		}
		fieldErr(t, c.RemoveRun(bg, f.Owner.ID, w.ID), "name", "run-w is merged; it stays.")
	}
}

// W-R35: a force-push off the approved head lifts the hold.
func TestApprovedHoldLiftsAfterForcePush(t *testing.T) {
	c, _, f := newFixture(t)
	r := gitOn(t, c, f)
	w, _ := approvedRunW(t, c, f, false)
	r.Checkout("run-w")
	r.Git("reset", "-q", "--hard", "main")
	r.WriteCommit("redo.md", "x\n", "redo")
	r.Checkout("main")
	if err := c.RemoveRun(bg, f.Owner.ID, w.ID); err != nil {
		t.Fatal(err)
	}
}

// W-R35: with no git, or no repo path, nothing can follow the approval, so
// the hold is lifted.
func TestApprovedHoldLiftsWithoutGitOrRepo(t *testing.T) {
	c, _, f := newFixture(t)
	gitOn(t, c, f)
	w, other := approvedRunW(t, c, f, false)
	keep := c.Git
	c.Git = nil
	if _, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{other.ID}}); err != nil {
		t.Fatal(err)
	}
	c.Git = keep
	_, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Remove: []string{other.ID}})
	fieldErr(t, err, "tickets", approvedHold)
	if _, err := c.UpdateProject(bg, f.Owner.ID, f.Project.ID, core.ProjectPatch{RepoPath: new("")}); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveRun(bg, f.Owner.ID, w.ID); err != nil {
		t.Fatal(err)
	}
}
