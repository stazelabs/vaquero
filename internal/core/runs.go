package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/runs"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// Runs (VAQ-137). A run is a named set of a project's tickets, worked on
// one branch and merged together. Its name is unique in its project and
// is what decisions.run_id holds (W-R1), so a decision asked naming a run
// before it was made lists under it. A run is unmerged until the sweep
// records the commit that reached main (merged_head, W-R14); a ticket is in
// at most one unmerged run, two unmerged runs never share a branch, and a
// ticket in one doesn't move to another project. Runs behave the same with
// the agent workflow on or off and make no ticket more or less ready
// (W-R23).

// MaxRunTickets is the most tickets a run holds.
const MaxRunTickets = 100

// maxRunBranch is the longest branch name a run takes.
const maxRunBranch = 200

// runName is a run's name as stored: lower-case letters, digits and
// hyphens, starting with a letter or digit, at most 40.
var runName = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,39}$")

const (
	runNameRule   = "Use lower-case letters, digits and hyphens, at most 40."
	runBranchRule = "Use a branch name git takes, at most 200 characters."
	runTooBig     = "A run holds at most 100 tickets."
	// archivedRuns is CreateTicket's refusal: an archived project takes no
	// new runs and no changes to its runs' tickets or branches.
	archivedRuns = "Restore this project to add tickets."
)

// RunInput is a new run: its name (any case; stored in lower case), its
// branch ("" is the name) and the tickets it starts with.
type RunInput struct {
	Name, Branch string
	TicketIDs    []string
}

// RunPatch changes a run: tickets to add and remove, and a new branch
// (nil keeps it; "" is the run's name).
type RunPatch struct {
	Add, Remove []string
	Branch      *string
}

// cleanRunName is a typed run name as stored: trimmed, in lower case.
func cleanRunName(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// runBranch is a branch as stored, "" for the default (the name), with
// its refusal.
func runBranch(f fields, branch, name string) string {
	b := strings.TrimSpace(branch)
	if b == "" {
		b = name
	}
	switch {
	case hasRefPrefix(b) || isGitHead(b):
		f.add("branch", ownBranchRule)
	case len(b) > maxRunBranch || !gitread.ValidRev(b):
		f.add("branch", runBranchRule)
	}
	return b
}

// hasRefPrefix reports a branch spelled as a ref path: git resolves
// heads/main to refs/heads/main, so each such prefix could name main.
func hasRefPrefix(b string) bool {
	for _, p := range []string{"refs/", "heads/", "remotes/", "tags/"} {
		if strings.HasPrefix(b, p) {
			return true
		}
	}
	return false
}

// isGitHead reports one of git's special ref names, which resolve to the
// checked-out or in-flight commit and not to a branch of the run's own.
func isGitHead(b string) bool {
	switch strings.ToUpper(b) {
	case "HEAD", "FETCH_HEAD", "ORIG_HEAD", "MERGE_HEAD", "CHERRY_PICK_HEAD":
		return true
	}
	return false
}

// ownBranchRule is the refusal of a run branch that is the project's main
// branch or a full ref: a run's push must never be able to reach main.
const ownBranchRule = "A run needs its own branch, not main."

// notMain refuses a run branch equal to the project's main branch, in any
// case (a case-insensitive file system resolves Main to main's ref).
func notMain(branch, main string) error {
	if main != "" && strings.EqualFold(branch, main) {
		return invalid("branch", ownBranchRule)
	}
	return nil
}

// ResolveRun finds a project's run by name in any case, trimmed;
// ErrNotFound when it has none of that name.
func ResolveRun(ctx context.Context, q *gen.Queries, projectID, name string) (gen.Run, error) {
	r, err := q.GetRunByName(ctx, gen.GetRunByNameParams{ProjectID: projectID, Name: cleanRunName(name)})
	if err != nil {
		return gen.Run{}, notFound(err, "get run")
	}
	return r, nil
}

// CreateRun makes a run in a project with the tickets given (none is
// fine). Joining moves a backlog or todo ticket to the project's first In
// progress status, without assigning or claiming it (W-R13). Refused: a
// name that isn't lower-case letters, digits and hyphens up to 40 (after
// lower-casing), an archived project, a name the project has, a branch git wouldn't take or
// another unmerged run of the project uses, and the tickets joinable
// refuses. One run.created event, a project event naming the tickets.
func (c *Core) CreateRun(ctx context.Context, by, projectID string, in RunInput) (gen.Run, error) {
	f := fields{}
	name := cleanRunName(in.Name)
	if !runName.MatchString(name) {
		f.add("name", runNameRule)
	}
	var branch string
	if f["name"] == "" || strings.TrimSpace(in.Branch) != "" {
		branch = runBranch(f, in.Branch, name)
	}
	if err := f.err(); err != nil {
		return gen.Run{}, err
	}
	ids := distinct(in.TicketIDs)
	var r gen.Run
	err := c.tx(ctx, func(q *gen.Queries) error {
		p, err := q.GetProject(ctx, projectID)
		if err != nil {
			return notFound(err, "get project")
		}
		if p.ArchivedAt.Valid {
			return invalid("project", archivedRuns)
		}
		if _, err := q.GetRunByName(ctx, gen.GetRunByNameParams{ProjectID: p.ID, Name: name}); err == nil {
			return invalid("name", "There's already a run called "+name+".")
		} else if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("get run: %w", err)
		}
		if err := notMain(branch, p.MainBranch); err != nil {
			return err
		}
		if err := branchFree(ctx, q, p.ID, "", branch); err != nil {
			return err
		}
		if len(ids) > MaxRunTickets {
			return invalid("tickets", runTooBig)
		}
		tickets, err := joinable(ctx, q, p, "", ids)
		if err != nil {
			return err
		}
		now := timefmt.Format(c.Now())
		r, err = q.InsertRun(ctx, gen.InsertRunParams{ID: idgen.New(), ProjectID: p.ID, Name: name, Branch: branch, CreatedBy: by, CreatedAt: now})
		if err != nil {
			return fmt.Errorf("insert run: %w", err)
		}
		moved, err := join(ctx, q, r.ID, tickets, now)
		if err != nil {
			return err
		}
		return c.emit(ctx, q, by, EvRunCreated, p.ID, "", RunPayload{RunID: r.ID, Name: r.Name, Branch: r.Branch, TicketIDs: nonNil(ids), Moved: moved})
	})
	return r, err
}

// UpdateRun adds tickets to a run, removes them, or changes its branch.
// Adding a ticket the run has, removing one it hasn't, or naming its own
// branch changes nothing, and a patch that changes nothing writes nothing.
// Added tickets move as joining does in CreateRun. Refused: any change to a
// merged run or to a run of an archived project, any change while a merge
// approval on the run is open ("Withdraw run-w's merge approval first.")
// or its latest answered one is an unheld Approve the sweep hasn't
// followed ("run-w's merge is approved; it can't change until the merge is
// in main."), on branch or tickets (W-R27, W-R32, W-R33), a branch another unmerged run is on, more
// than MaxRunTickets, and the tickets joinable refuses. One run.updated
// event naming the tickets added and removed.
func (c *Core) UpdateRun(ctx context.Context, by, runID string, patch RunPatch) (gen.Run, error) {
	hold := c.readApprovedHold(ctx, runID)
	var r gen.Run
	err := c.tx(ctx, func(q *gen.Queries) error {
		var err error
		if r, err = q.GetRun(ctx, runID); err != nil {
			return notFound(err, "get run")
		}
		p, err := q.GetProject(ctx, r.ProjectID)
		if err != nil {
			return fmt.Errorf("get project: %w", err)
		}
		rows, err := q.ListRunTickets(ctx, r.ID)
		if err != nil {
			return fmt.Errorf("list run tickets: %w", err)
		}
		has := map[string]bool{}
		for _, t := range rows {
			has[t.ID] = true
		}
		var add, remove []string
		for _, id := range distinct(patch.Remove) {
			if has[id] {
				remove = append(remove, id)
			}
		}
		for _, id := range distinct(patch.Add) {
			if !has[id] {
				add = append(add, id)
			}
		}
		branch := r.Branch
		if patch.Branch != nil {
			f := fields{}
			branch = runBranch(f, *patch.Branch, r.Name)
			if err := f.err(); err != nil {
				return err
			}
			if branch != r.Branch {
				if err := notMain(branch, p.MainBranch); err != nil {
					return err
				}
			}
		}
		moveBranch := branch != r.Branch
		if len(add) == 0 && len(remove) == 0 && !moveBranch {
			return nil
		}
		if p.ArchivedAt.Valid {
			return invalid("project", archivedRuns)
		}
		if r.MergedHead != "" {
			switch {
			case len(add) > 0:
				return invalid("tickets", r.Name+" is merged; make a new run.")
			case len(remove) > 0:
				return invalid("tickets", r.Name+" is merged; it stays.")
			default:
				return invalid("branch", r.Name+" is merged; it stays.")
			}
		}
		if moveBranch {
			if err := branchFree(ctx, q, p.ID, r.ID, branch); err != nil {
				return err
			}
			if err := noOpenMerge(ctx, q, r, p, hold, "branch"); err != nil {
				return err
			}
		}
		// W-R27: the tickets a merge approval asks about stay put while it
		// is open.
		if len(add) > 0 || len(remove) > 0 {
			if err := noOpenMerge(ctx, q, r, p, hold, "tickets"); err != nil {
				return err
			}
		}
		if len(rows)-len(remove)+len(add) > MaxRunTickets {
			return invalid("tickets", runTooBig)
		}
		tickets, err := joinable(ctx, q, p, r.ID, add)
		if err != nil {
			return err
		}
		for _, id := range remove {
			if err := q.RemoveRunTicket(ctx, gen.RemoveRunTicketParams{RunID: r.ID, TicketID: id}); err != nil {
				return fmt.Errorf("remove run ticket: %w", err)
			}
		}
		payload := RunPayload{RunID: r.ID, Name: r.Name, Added: add, Removed: remove, TicketIDs: nonNil(append(slices.Clone(add), remove...))}
		if moveBranch {
			if err := q.SetRunBranch(ctx, gen.SetRunBranchParams{Branch: branch, ID: r.ID}); err != nil {
				return fmt.Errorf("set run branch: %w", err)
			}
			r.Branch, payload.Branch = branch, branch
		}
		if payload.Moved, err = join(ctx, q, r.ID, tickets, timefmt.Format(c.Now())); err != nil {
			return err
		}
		return c.emit(ctx, q, by, EvRunUpdated, p.ID, "", payload)
	})
	return r, err
}

// RemoveRun removes an unmerged run and its list of tickets; the tickets
// stay where they are, and its decisions keep its name (W-R24). Refused:
// a merged run ("run-w is merged; it stays.") and one with an open merge
// approval or an approved head still on its branch (W-R32, W-R35). One
// run.removed event naming the tickets it held.
func (c *Core) RemoveRun(ctx context.Context, by, runID string) error {
	hold := c.readApprovedHold(ctx, runID)
	return c.tx(ctx, func(q *gen.Queries) error {
		r, err := q.GetRun(ctx, runID)
		if err != nil {
			return notFound(err, "get run")
		}
		if r.MergedHead != "" {
			return invalid("name", r.Name+" is merged; it stays.")
		}
		p, err := q.GetProject(ctx, r.ProjectID)
		if err != nil {
			return fmt.Errorf("get project: %w", err)
		}
		if err := noOpenMerge(ctx, q, r, p, hold, "name"); err != nil {
			return err
		}
		rows, err := q.ListRunTickets(ctx, r.ID)
		if err != nil {
			return fmt.Errorf("list run tickets: %w", err)
		}
		ids := make([]string, len(rows))
		for i, t := range rows {
			ids[i] = t.ID
		}
		if err := q.DeleteRun(ctx, r.ID); err != nil {
			return fmt.Errorf("delete run: %w", err)
		}
		return c.emit(ctx, q, by, EvRunRemoved, r.ProjectID, "", RunPayload{RunID: r.ID, Name: r.Name, TicketIDs: ids})
	})
}

// branchFree refuses a branch another unmerged run of the project (not
// runID) is on.
func branchFree(ctx context.Context, q *gen.Queries, projectID, runID, branch string) error {
	other, err := q.RunOnBranch(ctx, gen.RunOnBranchParams{ProjectID: projectID, Branch: branch})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("run on branch: %w", err)
	case other.ID == runID:
		return nil
	}
	return invalid("branch", other.Name+" already uses branch "+branch+".")
}

// approvedHold is, read with git before a run change's transaction,
// whether the run's latest answered merge approval, an Approve with a
// head (held or not), still holds the run (W-R32, W-R35, W-R36): it does
// while that head is on the run's branch or already in main (until Follow
// the run records it), which the transaction checks again by
// the facts it was read under. Without git or a repo path nothing can
// follow the approval, so it holds nothing; a repo that can't be read
// holds, as the sweep may follow it later.
type approvedHold struct {
	head, branch, repoPath, main, remote string
	holds                                bool
}

// readApprovedHold reads runID's approvedHold outside any transaction. A
// run or project that can't be read holds nothing here; the transaction
// refuses or reads again.
func (c *Core) readApprovedHold(ctx context.Context, runID string) approvedHold {
	q := gen.New(c.DB)
	r, err := q.GetRun(ctx, runID)
	if err != nil || r.MergedHead != "" {
		return approvedHold{}
	}
	p, err := q.GetProject(ctx, r.ProjectID)
	if err != nil {
		return approvedHold{}
	}
	head, err := q.RunApprovedHead(ctx, gen.RunApprovedHeadParams{ProjectID: p.ID, Name: r.Name})
	if err != nil {
		return approvedHold{}
	}
	h := approvedHold{head: head, branch: r.Branch, repoPath: p.RepoPath, main: p.MainBranch, remote: p.Remote}
	if head == "" {
		return h
	}
	g := c.runGit()
	repo, err := g.Open(ctx, p.RepoPath, p.MainBranch, p.Remote)
	if errors.Is(err, runs.ErrNoRepo) || errors.Is(err, gitread.ErrNoGit) || errors.Is(err, gitread.ErrOldGit) {
		return h
	}
	h.holds = true
	if err != nil {
		return h
	}
	tip, err := repo.BranchHead(ctx, r.Branch)
	switch {
	case errors.Is(err, gitread.ErrNoRev): // the branch is gone
	case err != nil:
		return h
	default:
		on, err := g.IsAncestor(ctx, repo, head, tip)
		if err != nil || on {
			return h
		}
	}
	// Off the branch: still held when the head is in main already (W-R36),
	// as Follow the run will record it. A pruned head is in neither.
	main, err := repo.Head(ctx)
	if err != nil {
		return h
	}
	in, err := g.IsAncestor(ctx, repo, head, main)
	if err == nil {
		h.holds = in
	}
	return h
}

// noOpenMerge refuses, on field, while a merge approval on the run is open
// ("Withdraw run-w's merge approval first.", W-R27), and while its latest
// answered one is an Approve, held or not, whose head is still on the
// run's branch or already in main and not yet followed ("run-w's merge is approved; it can't
// change until the merge is in main.", W-R32, W-R33, W-R35): the run that
// merges is the run that was approved. hold is what was read with git
// before the transaction; if the approval, the branch or the repo settings
// changed since, the run holds until a new try reads them again.
func noOpenMerge(ctx context.Context, q *gen.Queries, r gen.Run, p gen.Project, hold approvedHold, field string) error {
	n, err := q.CountOpenRunMerges(ctx, gen.CountOpenRunMergesParams{ProjectID: r.ProjectID, Name: r.Name})
	if err != nil {
		return fmt.Errorf("count open merges: %w", err)
	}
	if n > 0 {
		return invalid(field, "Withdraw "+r.Name+"'s merge approval first.")
	}
	if r.MergedHead != "" {
		return nil
	}
	head, err := q.RunApprovedHead(ctx, gen.RunApprovedHeadParams{ProjectID: r.ProjectID, Name: r.Name})
	if err != nil {
		return fmt.Errorf("run approved head: %w", err)
	}
	if head == "" {
		return nil
	}
	same := hold.head == head && hold.branch == r.Branch && hold.repoPath == p.RepoPath && hold.main == p.MainBranch && hold.remote == p.Remote
	if !same || hold.holds {
		return invalid(field, r.Name+"'s merge is approved; it can't change until the merge is in main.")
	}
	return nil
}

// joinable reads the tickets to add to a run of p (runID "" for a new
// one), refusing a missing ticket (ErrNotFound), one of another project, a
// design-tier one ("Design-tier tickets are planned, not run.") and one in
// another unmerged run, each on tickets.
func joinable(ctx context.Context, q *gen.Queries, p gen.Project, runID string, ids []string) ([]gen.Ticket, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]gen.Ticket, 0, len(ids))
	byID := map[string]gen.Ticket{}
	for _, id := range ids {
		t, err := q.GetTicket(ctx, id)
		if err != nil {
			return nil, notFound(err, "get ticket")
		}
		if t.ProjectID != p.ID {
			other, err := q.GetProject(ctx, t.ProjectID)
			if err != nil {
				return nil, fmt.Errorf("get project: %w", err)
			}
			return nil, invalid("tickets", TicketKey{Project: other.Key, Number: t.Number}.String()+" isn't in this project.")
		}
		if t.Tier == "design" {
			return nil, invalid("tickets", "Design-tier tickets are planned, not run.")
		}
		out = append(out, t)
		byID[t.ID] = t
	}
	in, err := q.UnmergedRunOfTickets(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("unmerged runs: %w", err)
	}
	for _, id := range ids { // in the order given, so the message names the first
		for _, row := range in {
			if row.TicketID == id && row.RunID != runID {
				return nil, invalid("tickets", TicketKey{Project: p.Key, Number: byID[id].Number}.String()+" is in "+row.Name+" already.")
			}
		}
	}
	return out, nil
}

// join adds tickets to a run, moving each backlog or todo one to the first
// In progress status (W-R13); done, cancelled, in progress and in review
// stay. It returns the moves for the caller's event.
func join(ctx context.Context, q *gen.Queries, runID string, tickets []gen.Ticket, now string) ([]MovedTicket, error) {
	var moved []MovedTicket
	for _, t := range tickets {
		if err := q.AddRunTicket(ctx, gen.AddRunTicketParams{RunID: runID, TicketID: t.ID, AddedAt: now}); err != nil {
			return nil, fmt.Errorf("add run ticket: %w", err)
		}
		st, err := q.GetStatus(ctx, t.StatusID)
		if err != nil {
			return nil, fmt.Errorf("get status: %w", err)
		}
		if st.Category != "backlog" && st.Category != "todo" {
			continue
		}
		m, err := moveToCategory(ctx, q, t, "in_progress", now)
		if err != nil {
			return nil, err
		}
		moved = append(moved, m)
	}
	return moved, nil
}

// unmergedRunOf names the first of ids (in their order) that is in an
// unmerged run, with the run's name; "" when none is.
func unmergedRunOf(ctx context.Context, q *gen.Queries, ids []string) (ticketID, run string, err error) {
	rows, err := q.UnmergedRunOfTickets(ctx, ids)
	if err != nil {
		return "", "", fmt.Errorf("unmerged runs: %w", err)
	}
	for _, id := range ids {
		for _, row := range rows {
			if row.TicketID == id {
				return id, row.Name, nil
			}
		}
	}
	return "", "", nil
}

// distinct is ids without blanks and repeats, in their first order.
func distinct(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// sameIDs reports whether a and b hold the same ids, in any order and
// counting repeats once.
func sameIDs(a, b []string) bool {
	a, b = distinct(a), distinct(b)
	if len(a) != len(b) {
		return false
	}
	in := map[string]bool{}
	for _, id := range a {
		in[id] = true
	}
	for _, id := range b {
		if !in[id] {
			return false
		}
	}
	return true
}
