package core

import (
	"context"
	"errors"
	"fmt"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// FollowRuns records the runs whose approved head has reached main (W-R14,
// Follow the run): every sweep tick, for each unmerged run in a
// non-archived project with a repo whose latest answered merge approval
// was answered Approve with a head and isn't held (W-R28: a held approval
// waits for the owner's Go) (ListFollowCandidates), it asks git,
// outside any transaction, whether that head is in main (runs.Git's kept
// answers). For each that is, one transaction reads the candidate again,
// sets runs.merged_head, moves the tickets the approval named that are
// still in the run and aren't done or cancelled to the project's first
// Done status (W-R32), and writes one run.merged
// event by the run's maker. Once recorded the run is never followed
// again, so a ticket moved back out of Done stays put. Without git, or
// with a repo that can't be read, a candidate waits (logged at warn once
// per run per process). An approved head that never reaches main stays a
// candidate: each tick costs one open and one main head per repo, and a
// merge-base only when main has moved. It returns how many runs it recorded.
func (c *Core) FollowRuns(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	g := c.runGit()
	if g.Repos() == nil {
		return 0, nil
	}
	cands, err := gen.New(c.DB).ListFollowCandidates(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("follow candidates: %w", err)
	}
	type repoHead struct {
		repo *gitread.Repo
		main string
		err  error
	}
	opened := map[[3]string]repoHead{}
	n := 0
	for _, cand := range cands {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		key := [3]string{cand.RepoPath, cand.MainBranch, cand.Remote}
		rh, ok := opened[key]
		if !ok {
			rh.repo, rh.err = g.Open(ctx, cand.RepoPath, cand.MainBranch, cand.Remote)
			if rh.err == nil {
				rh.main, rh.err = rh.repo.Head(ctx)
			}
			opened[key] = rh
		}
		in := false
		err := rh.err
		if err == nil {
			in, err = g.IsAncestor(ctx, rh.repo, cand.Head, rh.main)
			if errors.Is(err, gitread.ErrNoRev) { // pruned after a force-push: never in main
				in, err = false, nil
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return n, ctx.Err()
			}
			if c.Logger != nil && g.FirstWarning(cand.ID) {
				c.Logger.WarnContext(ctx, "can't follow run", "run", cand.Name, "project_id", cand.ProjectID, "err", err)
			}
			continue
		}
		if !in {
			continue
		}
		merged, err := c.recordMerge(ctx, cand)
		if err != nil {
			return n, err
		}
		if merged {
			n++
		}
	}
	return n, nil
}

// recordMerge records cand's merge, unless it changed since it was read
// (then false and nothing written).
func (c *Core) recordMerge(ctx context.Context, cand gen.ListFollowCandidatesRow) (bool, error) {
	merged := false
	err := c.tx(ctx, func(q *gen.Queries) error {
		rows, err := q.ListFollowCandidates(ctx, cand.ID)
		if err != nil {
			return fmt.Errorf("follow candidate: %w", err)
		}
		if len(rows) != 1 {
			return nil
		}
		cur := rows[0]
		if cur.DecisionID != cand.DecisionID || cur.Head != cand.Head || cur.RepoPath != cand.RepoPath || cur.MainBranch != cand.MainBranch || cur.Remote != cand.Remote {
			return nil
		}
		if err := q.SetRunMerged(ctx, gen.SetRunMergedParams{MergedHead: cur.Head, ID: cur.ID}); err != nil {
			return fmt.Errorf("set run merged: %w", err)
		}
		tickets, err := q.ListRunTickets(ctx, cur.ID)
		if err != nil {
			return fmt.Errorf("list run tickets: %w", err)
		}
		// W-R32: only the tickets the approval named move; a ticket in the
		// run that it didn't name isn't in the approved head.
		named, err := q.ListDecisionTicketIDs(ctx, cur.DecisionID)
		if err != nil {
			return fmt.Errorf("decision tickets: %w", err)
		}
		approved := map[string]bool{}
		for _, id := range named {
			approved[id] = true
		}
		stamp := timefmt.Format(c.Now())
		ids := make([]string, len(tickets))
		var moved []MovedTicket
		for i, row := range tickets {
			ids[i] = row.ID
			if row.Category == "done" || row.Category == "cancelled" || !approved[row.ID] {
				continue
			}
			t, err := q.GetTicket(ctx, row.ID)
			if err != nil {
				return fmt.Errorf("get ticket: %w", err)
			}
			m, err := moveToCategory(ctx, q, t, "done", stamp)
			if err != nil {
				return err
			}
			moved = append(moved, m)
		}
		merged = true
		return c.emit(ctx, q, cur.CreatedBy, EvRunMerged, cur.ProjectID, "", RunPayload{
			RunID: cur.ID, Name: cur.Name, Head: cur.Head, TicketIDs: nonNil(ids), Moved: moved,
		})
	})
	if err != nil {
		return false, err
	}
	return merged, nil
}
