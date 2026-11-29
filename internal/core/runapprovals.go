package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/runs"
)

// Merge and release approvals on runs (VAQ-137, W-R15, W-R16). A merge
// approval names one run (decisions.run_id) and pins its branch head when
// asked (decisions.head), read with git before the transaction; asking it
// moves the run's backlog, todo and in-progress tickets to In review
// (W-R13), and an Approve is refused once the branch has moved
// (checkAskedHead). A release approval names its version tag
// (decisions.tag) and the merged runs it covers, each run's merged head
// pinned in release_runs. Vaquero never merges, tags or pushes.

// Limits on a release approval.
const (
	maxReleaseRuns = 50
	maxTag         = 200
)

const (
	tagRule       = "Give the version tag, such as v0.1.11."
	releaseRuns   = "Name the runs this release covers."
	onlyMergeRun  = "A merge approval names one run."
	nameMergeRun  = "Name the run to merge."
	onlyRelease   = "Only a release approval names runs."
	onlyTag       = "Only a release approval has a tag."
	askAgainRuns  = "The runs changed while asking; ask again."
	askAgainMerge = "The run's branch changed while asking; ask again."
)

// subjectOf is in's approval subject, "" for any other kind.
func subjectOf(in DecisionInput) string {
	if strings.TrimSpace(in.Kind) != DecisionApproval {
		return ""
	}
	return strings.TrimSpace(in.Subject)
}

// runFields checks and tidies what a decision says of runs: every run name
// in lower case (so a decision asked with "Run-1" lists under run-1,
// W-R1); a release folds its run into its runs and keeps no run of its
// own; only a release takes runs and a tag. A merge's run is required.
func runFields(in DecisionInput) (DecisionInput, error) {
	in.RunID = cleanRunName(in.RunID)
	in.Tag = strings.TrimSpace(in.Tag)
	var names []string
	for _, n := range in.Runs {
		if n = cleanRunName(n); n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	switch subjectOf(in) {
	case "merge":
		switch {
		case len(names) > 0:
			return in, invalid("runs", onlyMergeRun)
		case in.Tag != "":
			return in, invalid("tag", onlyTag)
		case in.RunID == "":
			return in, invalid("run", nameMergeRun)
		}
	case "release":
		if in.RunID != "" && !slices.Contains(names, in.RunID) {
			names = append([]string{in.RunID}, names...)
		}
		in.RunID = ""
		switch {
		case in.Tag == "" || len(in.Tag) > maxTag || !gitread.ValidRev(in.Tag):
			return in, invalid("tag", tagRule)
		case len(names) == 0:
			return in, invalid("runs", releaseRuns)
		case len(names) > maxReleaseRuns:
			return in, invalid("runs", "Name at most 50 runs.")
		}
	default:
		if len(names) > 0 {
			return in, invalid("runs", onlyRelease)
		}
		if in.Tag != "" {
			return in, invalid("tag", onlyTag)
		}
	}
	in.Runs = names
	return in, nil
}

// noRun is the refusal of a run name the project hasn't got.
func noRun(name, key, field string) error {
	return invalid(field, "There's no run called "+name+" in "+key+".")
}

// askedRuns is what a merge or release approval pins, read with git
// before its transaction, which checks it again.
type askedRuns struct {
	run              gen.Run // a merge's run, as read
	head             string  // its branch head
	repoPath, main   string  // the repo settings the head was read under
	release          []releasePin
	releaseProjectID string
}

// releasePin is one run a release covers, with its merged head.
type releasePin struct {
	run  gen.Run
	head string
}

// pinRuns reads, outside any transaction, what a merge or release approval
// pins. A project that doesn't exist is left to the transaction to refuse.
func (c *Core) pinRuns(ctx context.Context, in DecisionInput) (askedRuns, error) {
	var a askedRuns
	q := gen.New(c.DB)
	p, err := q.GetProject(ctx, in.ProjectID)
	if err != nil {
		return a, nil
	}
	a.repoPath, a.main = p.RepoPath, p.MainBranch
	switch subjectOf(in) {
	case "merge":
		r, err := q.GetRunByName(ctx, gen.GetRunByNameParams{ProjectID: p.ID, Name: in.RunID})
		if errors.Is(err, sql.ErrNoRows) {
			return a, noRun(in.RunID, p.Key, "run")
		}
		if err != nil {
			return a, fmt.Errorf("get run: %w", err)
		}
		if r.MergedHead != "" {
			return a, invalid("run", r.Name+" is merged already.")
		}
		a.run = r
		a.head, err = c.branchHead(ctx, p, r)
		if err != nil {
			return a, invalid("run", "Can't read "+r.Name+"'s branch: "+branchReason(err, r.Branch))
		}
	case "release":
		a.releaseProjectID = p.ID
		rows, err := q.ListRunMergeState(ctx, gen.ListRunMergeStateParams{ProjectID: p.ID, Names: in.Runs})
		if err != nil {
			return a, fmt.Errorf("run merge state: %w", err)
		}
		var repo *gitread.Repo
		var mainHead string
		for _, name := range in.Runs {
			i := slices.IndexFunc(rows, func(r gen.ListRunMergeStateRow) bool { return r.Name == name })
			if i < 0 {
				return a, noRun(name, p.Key, "runs")
			}
			row := rows[i]
			run := gen.Run{ID: row.ID, ProjectID: row.ProjectID, Name: row.Name, Branch: row.Branch, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, MergedHead: row.MergedHead}
			if row.MergedHead != "" {
				a.release = append(a.release, releasePin{run: run, head: row.MergedHead})
				continue
			}
			if row.ApprovedHead == "" || row.ApprovedHeld == 1 { // a held Approve isn't a go (W-R28)
				return a, invalid("runs", name+" isn't merged.")
			}
			// Approved but not yet followed by the sweep: merged when git
			// finds its head in main.
			if repo == nil {
				if repo, mainHead, err = c.openProjectRepo(ctx, p); err != nil {
					return a, invalid("runs", cantRead(err))
				}
			}
			merged, err := c.runGit().IsAncestor(ctx, repo, row.ApprovedHead, mainHead)
			if err != nil {
				return a, invalid("runs", cantRead(err))
			}
			if !merged {
				return a, invalid("runs", name+" isn't merged.")
			}
			a.release = append(a.release, releasePin{run: run, head: row.ApprovedHead})
		}
	}
	return a, nil
}

// branchHead is r's branch head in p's repo.
func (c *Core) branchHead(ctx context.Context, p gen.Project, r gen.Run) (string, error) {
	repo, err := c.runGit().Open(ctx, p.RepoPath, p.MainBranch, p.Remote)
	if err != nil {
		return "", err
	}
	return repo.BranchHead(ctx, r.Branch)
}

// branchReason is why a run's branch can't be read, ending a sentence.
func branchReason(err error, branch string) string {
	if errors.Is(err, gitread.ErrNoRev) {
		return "there's no branch " + branch + " in the repo."
	}
	return runs.Reason(err)
}

// recordRuns writes, inside the ask's transaction, what a merge or release
// approval d pinned, checking it is still so, and returns the tickets a
// merge approval names (the run's open ones when none were given) with the
// moves to In review for its event.
func recordRuns(ctx context.Context, q *gen.Queries, d *gen.Decision, p gen.Project, tickets []string, a askedRuns, now string) ([]string, []MovedTicket, error) {
	switch d.Subject {
	case "merge":
		r, err := q.GetRun(ctx, a.run.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, noRun(a.run.Name, p.Key, "run")
		}
		if err != nil {
			return nil, nil, fmt.Errorf("get run: %w", err)
		}
		if r.MergedHead != "" {
			return nil, nil, invalid("run", r.Name+" is merged already.")
		}
		if r.Branch != a.run.Branch || p.RepoPath != a.repoPath || p.MainBranch != a.main {
			return nil, nil, invalid("run", askAgainMerge)
		}
		rows, err := q.ListRunTickets(ctx, r.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("list run tickets: %w", err)
		}
		inRun := map[string]bool{}
		for _, t := range rows {
			inRun[t.ID] = true
		}
		for _, id := range tickets {
			if !inRun[id] {
				t, err := q.GetTicket(ctx, id)
				if err != nil {
					return nil, nil, fmt.Errorf("get ticket: %w", err)
				}
				return nil, nil, invalid("tickets", TicketKey{Project: p.Key, Number: t.Number}.String()+" isn't in "+r.Name+".")
			}
		}
		if len(tickets) == 0 {
			for _, t := range rows {
				if t.Category != "done" && t.Category != "cancelled" {
					tickets = append(tickets, t.ID)
				}
			}
		}
		var moved []MovedTicket
		for _, row := range rows {
			if row.Category != "backlog" && row.Category != "todo" && row.Category != "in_progress" {
				continue
			}
			t, err := q.GetTicket(ctx, row.ID)
			if err != nil {
				return nil, nil, fmt.Errorf("get ticket: %w", err)
			}
			m, err := moveToCategory(ctx, q, t, "in_review", now)
			if err != nil {
				return nil, nil, err
			}
			moved = append(moved, m)
		}
		d.Head = a.head
		return tickets, moved, nil
	case "release":
		if a.releaseProjectID != p.ID {
			return nil, nil, invalid("runs", askAgainRuns)
		}
		for _, pin := range a.release {
			r, err := q.GetRun(ctx, pin.run.ID)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, nil, invalid("runs", askAgainRuns)
			}
			if err != nil {
				return nil, nil, fmt.Errorf("get run: %w", err)
			}
			if r.MergedHead != "" && r.MergedHead != pin.head {
				return nil, nil, invalid("runs", askAgainRuns)
			}
		}
	}
	return tickets, nil, nil
}

// recordReleaseRuns writes a release approval's runs once the decision is.
func recordReleaseRuns(ctx context.Context, q *gen.Queries, d gen.Decision, a askedRuns) error {
	if d.Subject != "release" {
		return nil
	}
	for _, pin := range a.release {
		if err := q.InsertReleaseRun(ctx, gen.InsertReleaseRunParams{DecisionID: d.ID, RunID: pin.run.ID, Head: pin.head}); err != nil {
			return fmt.Errorf("insert release run: %w", err)
		}
	}
	return nil
}

// approveLike says an answer reads as Approve, chosen or typed: both are
// checked against the pinned head, since the stored answer is what the
// run's state and the sweep read.
func approveLike(a Answer) bool {
	return strings.EqualFold(strings.TrimSpace(norm.NFC.String(a.Option)), ApproveLabel) ||
		strings.EqualFold(strings.TrimSpace(norm.NFC.String(a.Text)), ApproveLabel)
}

// headVerdict is, read before an Approve's transaction, the branch head
// of a merge approval's run now ("" when the branch or run is gone), or
// why it couldn't be read.
type headVerdict struct {
	head string
	err  error
}

// checkAskedHead reads a merge approval's run's branch head, outside any
// transaction (W-R15). A decision that isn't a merge approval with a head
// needs nothing.
func (c *Core) checkAskedHead(ctx context.Context, decisionID string) headVerdict {
	q := gen.New(c.DB)
	d, err := q.GetDecision(ctx, decisionID)
	if err != nil || d.Kind != DecisionApproval || d.Subject != "merge" || d.Head == "" {
		return headVerdict{}
	}
	p, err := q.GetProject(ctx, d.ProjectID)
	if err != nil {
		return headVerdict{err: err}
	}
	r, err := q.GetRunByName(ctx, gen.GetRunByNameParams{ProjectID: p.ID, Name: d.RunID.String})
	if errors.Is(err, sql.ErrNoRows) {
		return headVerdict{}
	}
	if err != nil {
		return headVerdict{err: err}
	}
	head, err := c.branchHead(ctx, p, r)
	if errors.Is(err, gitread.ErrNoRev) {
		return headVerdict{}
	}
	return headVerdict{head: head, err: err}
}

// headUnchanged refuses an Approve of merge approval d when its run's
// branch moved or went since it was asked, or couldn't be checked; never
// a silent pass. A merge approval asked before runs (no head) is taken.
func headUnchanged(d gen.Decision, v headVerdict) error {
	if d.Subject != "merge" || d.Head == "" {
		return nil
	}
	name := d.RunID.String
	if v.err != nil {
		return invalid("answer", "Can't check "+name+"'s branch: "+runs.Reason(v.err))
	}
	if v.head != d.Head {
		return invalid("answer", name+"'s branch moved since this was asked; ask again.")
	}
	return nil
}
