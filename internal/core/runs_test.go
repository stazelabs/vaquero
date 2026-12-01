package core_test

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

const nameRule = "Use lower-case letters, digits and hyphens, at most 40."

func init() {
	ops = append(ops,
		coreOp{"CreateRun",
			func(c *core.Core, f fixture) error {
				_, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
				return err
			},
			func(c *core.Core, f fixture) error {
				_, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run_w", TicketIDs: []string{f.T1.ID}})
				return err
			}},
		coreOp{"UpdateRun",
			func(c *core.Core, f fixture) error {
				_, err := c.UpdateRun(bg, f.Owner.ID, f.Run.ID, core.RunPatch{Add: []string{f.T2.ID}})
				return err
			},
			func(c *core.Core, f fixture) error {
				_, err := c.UpdateRun(bg, f.Owner.ID, f.Run.ID, core.RunPatch{Add: []string{f.O1.ID}})
				return err
			}},
		coreOp{"RemoveRun",
			func(c *core.Core, f fixture) error { return c.RemoveRun(bg, f.Owner.ID, f.Run.ID) },
			func(c *core.Core, f fixture) error { return c.RemoveRun(bg, f.Owner.ID, "no-such-run") }},
	)
	withRun := func(t *testing.T, c *core.Core, f *fixture) {
		t.Helper()
		r, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
		if err != nil {
			t.Fatal(err)
		}
		f.Run = r
	}
	opSetup["UpdateRun"] = withRun
	opSetup["RemoveRun"] = withRun
}

// statusOf is the fixture project's first status of a category.
func statusOf(t *testing.T, f fixture, category string) gen.Status {
	t.Helper()
	for _, s := range f.Statuses {
		if s.Category == category {
			return s
		}
	}
	t.Fatalf("no %s status", category)
	return gen.Status{}
}

// merge marks a run merged, as Task 2's sweep will.
func merge(t *testing.T, c *core.Core, runID string) {
	t.Helper()
	if _, err := c.DB.Exec(`UPDATE runs SET merged_head = 'abc1234' WHERE id = ?`, runID); err != nil {
		t.Fatal(err)
	}
}

// askMerge asks a merge approval on run, giving the project a repo with the
// run's branch first when it has none (a merge approval pins the head).
func askMerge(t *testing.T, c *core.Core, f fixture, run string, tickets ...string) gen.Decision {
	t.Helper()
	r, err := core.ResolveRun(bg, gen.New(c.DB), f.Project.ID, run)
	if err != nil {
		t.Fatal(err)
	}
	branchOn(t, c, f, r.Branch)
	d, err := c.AskDecision(bg, f.Owner.ID, core.DecisionInput{
		ProjectID: f.Project.ID, TicketIDs: tickets, RunID: run, Kind: core.DecisionApproval, Subject: "merge",
		Question: "Merge " + run + "?",
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func runPayload(t *testing.T, c *core.Core) core.RunPayload {
	t.Helper()
	var raw string
	if err := c.DB.QueryRow(`SELECT payload FROM events ORDER BY seq DESC LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var p core.RunPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// W-R1, Review focus 2: names are lower-cased, checked and unique in the
// project; a decision naming a run before it was made lists under it.
func TestRunNames(t *testing.T) {
	c, d, f := newFixture(t)
	asked, err := c.AskDecision(bg, f.Owner.ID, core.DecisionInput{
		ProjectID: f.Project.ID, TicketIDs: []string{f.T2.ID}, RunID: "run-1", Kind: core.DecisionQuestion,
		Question: "Which order?", Options: []core.Option{{Label: "A"}, {Label: "B"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: " Run-W ", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "run-w" || r.Branch != "run-w" || r.CreatedBy != f.Owner.ID || r.MergedHead != "" {
		t.Fatalf("%+v", r)
	}
	if lastKind(t, c) != core.EvRunCreated {
		t.Fatal(lastKind(t, c))
	}
	if p := runPayload(t, c); p.RunID != r.ID || p.Name != "run-w" || p.Branch != "run-w" || !equalIDs(p.TicketIDs, f.T1.ID) {
		t.Fatalf("payload %+v", p)
	}
	for _, bad := range []string{"-x", "x_y", strings.Repeat("a", 41), "", "run w", "rün"} {
		_, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: bad})
		fieldErr(t, err, "name", nameRule)
	}
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: strings.Repeat("a", 40), Branch: "forty"}); err != nil {
		t.Fatal(err)
	}
	_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "RUN-W", Branch: "elsewhere"})
	fieldErr(t, err, "name", "There's already a run called run-w.")
	// The same name in another project is another run.
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Other.ID, core.RunInput{Name: "run-w"}); err != nil {
		t.Fatal(err)
	}

	one, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-1"})
	if err != nil {
		t.Fatal(err)
	}
	ds, err := d.RQ.ListRunDecisions(bg, gen.ListRunDecisionsParams{ProjectID: f.Project.ID, Name: one.Name})
	if err != nil || len(ds) != 1 || ds[0].ID != asked.ID {
		t.Fatalf("run-1's decisions %v %v", ds, err)
	}
	got, err := core.ResolveRun(bg, d.RQ, f.Project.ID, "  RUN-1 ")
	if err != nil || got.ID != one.ID {
		t.Fatalf("resolve %+v %v", got, err)
	}
	if _, err := core.ResolveRun(bg, d.RQ, f.Project.ID, "run-9"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing run: %v", err)
	}
	if _, err := core.ResolveRun(bg, d.RQ, f.Other.ID, "run-1"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("another project's run: %v", err)
	}
}

// W-R12: the branch defaults to the name, two unmerged runs never share
// one, and it changes only while no merge approval is open.
func TestRunBranch(t *testing.T) {
	c, d, f := newFixture(t)
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-x", Branch: "run-w"})
	fieldErr(t, err, "branch", "run-w already uses branch run-w.")
	for _, bad := range []string{"a..b", "-x", "x~1", "feat/", strings.Repeat("b", 201)} {
		_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-x", Branch: bad})
		fieldErr(t, err, "branch", "")
	}
	// A run never takes main or a full ref as its branch (VAQ-323).
	for _, bad := range []string{"main", " main ", "refs/heads/main", "refs/heads/x", "heads/main", "remotes/origin/x", "tags/v1", "Main", "MAIN", "HEAD", "head", "FETCH_HEAD", "orig_head", "MERGE_HEAD", "Cherry_Pick_Head"} {
		_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-x", Branch: bad})
		fieldErr(t, err, "branch", "A run needs its own branch, not main.")
	}
	_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "main"})
	fieldErr(t, err, "branch", "A run needs its own branch, not main.")
	x, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-x", Branch: " feat/x "})
	if err != nil || x.Branch != "feat/x" {
		t.Fatalf("%+v %v", x, err)
	}
	_, err = c.UpdateRun(bg, f.Owner.ID, x.ID, core.RunPatch{Branch: new("run-w")})
	fieldErr(t, err, "branch", "run-w already uses branch run-w.")
	for _, bad := range []string{"main", "refs/heads/main", "heads/main", "Main"} {
		_, err = c.UpdateRun(bg, f.Owner.ID, x.ID, core.RunPatch{Branch: new(bad)})
		fieldErr(t, err, "branch", "A run needs its own branch, not main.")
	}

	// An open merge approval holds the branch.
	m := askMerge(t, c, f, "run-w", f.T1.ID)
	snap := snapshot(t, d)
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Branch: new("run-w-2")})
	fieldErr(t, err, "branch", "Withdraw run-w's merge approval first.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused change wrote")
	}
	// The same branch is no change, even while it is held.
	before := eventCount(t, d)
	if _, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Branch: new("run-w")}); err != nil || eventCount(t, d) != before {
		t.Fatalf("no-op wrote: %v", err)
	}
	if err := c.WithdrawDecision(bg, f.Owner.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	got, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Branch: new("run-w-2")})
	if err != nil || got.Branch != "run-w-2" {
		t.Fatalf("%+v %v", got, err)
	}
	if p := runPayload(t, c); lastKind(t, c) != core.EvRunUpdated || p.Branch != "run-w-2" || p.Name != "run-w" {
		t.Fatalf("%s %+v", lastKind(t, c), p)
	}
	// A merged run's branch is free again.
	merge(t, c, w.ID)
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-y", Branch: "run-w-2"}); err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Branch: new("run-w-3")})
	fieldErr(t, err, "branch", "run-w is merged; it stays.")
}

// W-R24: a ticket is in at most one unmerged run.
func TestTicketInOneUnmergedRun(t *testing.T) {
	c, d, f := newFixture(t)
	a, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-a", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-b", TicketIDs: []string{f.T2.ID, f.T1.ID}})
	fieldErr(t, err, "tickets", "VAQ-1 is in run-a already.")
	b, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-b"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdateRun(bg, f.Owner.ID, b.ID, core.RunPatch{Add: []string{f.T1.ID}})
	fieldErr(t, err, "tickets", "VAQ-1 is in run-a already.")
	// Adding a ticket the run has, or removing one it hasn't, is no change.
	before := eventCount(t, d)
	if _, err := c.UpdateRun(bg, f.Owner.ID, a.ID, core.RunPatch{Add: []string{f.T1.ID}, Remove: []string{f.T2.ID}}); err != nil || eventCount(t, d) != before {
		t.Fatalf("no-op wrote: %v", err)
	}
	if _, err := c.UpdateRun(bg, f.Owner.ID, a.ID, core.RunPatch{}); err != nil || eventCount(t, d) != before {
		t.Fatalf("empty patch wrote: %v", err)
	}
	merge(t, c, a.ID)
	if _, err := c.UpdateRun(bg, f.Owner.ID, b.ID, core.RunPatch{Add: []string{f.T1.ID}}); err != nil {
		t.Fatal(err)
	}
	p := runPayload(t, c)
	if !equalIDs(p.Added, f.T1.ID) || len(p.Removed) != 0 || !equalIDs(p.TicketIDs, f.T1.ID) {
		t.Fatalf("payload %+v", p)
	}
	// Each ticket's newest run, merged or not.
	runs, err := d.RQ.ListTicketRuns(bg, []string{f.T1.ID, f.T2.ID})
	if err != nil || len(runs) != 1 || runs[0].Name != "run-b" || runs[0].Merged != 0 {
		t.Fatalf("ticket runs %+v %v", runs, err)
	}
	// Removing hands the ticket back; the payload names it.
	if _, err := c.UpdateRun(bg, f.Owner.ID, b.ID, core.RunPatch{Remove: []string{f.T1.ID}}); err != nil {
		t.Fatal(err)
	}
	if p := runPayload(t, c); !equalIDs(p.Removed, f.T1.ID) || !equalIDs(p.TicketIDs, f.T1.ID) {
		t.Fatalf("payload %+v", p)
	}
	runs, _ = d.RQ.ListTicketRuns(bg, []string{f.T1.ID})
	if len(runs) != 1 || runs[0].Name != "run-a" || runs[0].Merged != 1 {
		t.Fatalf("ticket runs after removal %+v", runs)
	}
}

// W-R24: another project's ticket, a design-tier ticket, a merged run, and
// more than MaxRunTickets.
func TestRunRefusals(t *testing.T) {
	c, d, f := newFixture(t)
	_, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.O1.ID}})
	fieldErr(t, err, "tickets", "OTH-1 isn't in this project.")
	design := "design"
	if _, err := c.PatchTicket(bg, f.Owner.ID, f.T2.ID, core.TicketPatch{Tier: &design}, 0); err != nil {
		t.Fatal(err)
	}
	_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T2.ID}})
	fieldErr(t, err, "tickets", "Design-tier tickets are planned, not run.")
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{"no-such-ticket"}}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing ticket: %v", err)
	}
	if _, err := c.CreateRun(bg, f.Owner.ID, "no-such-project", core.RunInput{Name: "run-w"}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing project: %v", err)
	}
	if _, err := c.UpdateRun(bg, f.Owner.ID, "no-such-run", core.RunPatch{Add: []string{f.T1.ID}}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing run: %v", err)
	}

	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	merge(t, c, w.ID)
	t3, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "Third"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{t3.ID}})
	fieldErr(t, err, "tickets", "run-w is merged; make a new run.")
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Remove: []string{f.T1.ID}})
	fieldErr(t, err, "tickets", "run-w is merged; it stays.")

	ids := []string{f.T1.ID, t3.ID}
	for len(ids) <= core.MaxRunTickets {
		tk, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "More"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tk.ID)
	}
	snap := snapshot(t, d)
	_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-big", TicketIDs: ids})
	fieldErr(t, err, "tickets", "A run holds at most 100 tickets.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused run wrote")
	}
	big, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-big", TicketIDs: ids[1:]})
	if err != nil {
		t.Fatal(err)
	}
	snap = snapshot(t, d)
	_, err = c.UpdateRun(bg, f.Owner.ID, big.ID, core.RunPatch{Add: ids[:1]})
	fieldErr(t, err, "tickets", "A run holds at most 100 tickets.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused add wrote")
	}
	// Removing one makes room in the same patch.
	if _, err := c.UpdateRun(bg, f.Owner.ID, big.ID, core.RunPatch{Add: ids[:1], Remove: ids[1:2]}); err != nil {
		t.Fatal(err)
	}
}

// W-R13, Review focus 6: joining moves backlog and todo tickets to the
// first In progress status, in the run's own event; the rest stay.
func TestRunJoinMovesTickets(t *testing.T) {
	c, d, f := newFixture(t)
	k := newClock(c)
	byCat := map[string]gen.Ticket{}
	var ids []string
	for _, cat := range []string{"backlog", "todo", "in_progress", "in_review", "done", "cancelled"} {
		tk, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: cat, StatusID: statusOf(t, f, cat).ID})
		if err != nil {
			t.Fatal(err)
		}
		byCat[cat] = tk
		ids = append(ids, tk.ID)
	}
	k.t = k.t.Add(time3h)
	before := eventCount(t, d)
	if _, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: ids}); err != nil {
		t.Fatal(err)
	}
	if eventCount(t, d) != before+1 {
		t.Fatalf("events %d", eventCount(t, d)-before)
	}
	inProgress := statusOf(t, f, "in_progress")
	p := runPayload(t, c)
	if len(p.Moved) != 2 {
		t.Fatalf("moved %+v", p.Moved)
	}
	for i, cat := range []string{"backlog", "todo"} {
		from := statusOf(t, f, cat)
		if m := p.Moved[i]; m.TicketID != byCat[cat].ID || m.FromStatus != from.Name || m.ToStatus != inProgress.Name {
			t.Fatalf("moved[%d] %+v", i, m)
		}
	}
	for cat, tk := range byCat {
		now, err := d.RQ.GetTicket(bg, tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		moves := cat == "backlog" || cat == "todo"
		switch {
		case moves && (now.StatusID != inProgress.ID || now.StatusChangedAt == tk.StatusChangedAt || now.Version != tk.Version+1):
			t.Errorf("%s didn't move: %+v", cat, now)
		case !moves && (now.StatusID != tk.StatusID || now.Version != tk.Version):
			t.Errorf("%s moved: %+v", cat, now)
		}
		if now.AssigneeID.Valid || now.ClaimedBy.Valid {
			t.Errorf("%s assigned or claimed", cat)
		}
	}
	// Adding moves too, in the run.updated event.
	r, _ := core.ResolveRun(bg, d.RQ, f.Project.ID, "run-w")
	if _, err := c.UpdateRun(bg, f.Owner.ID, r.ID, core.RunPatch{Add: []string{f.T1.ID}}); err != nil {
		t.Fatal(err)
	}
	if p := runPayload(t, c); len(p.Moved) != 1 || p.Moved[0].TicketID != f.T1.ID || p.Moved[0].ToStatus != inProgress.Name {
		t.Fatalf("update moved %+v", p.Moved)
	}
}

// An archived project takes no new runs and no run changes; its runs can
// still be removed.
func TestRunArchivedProject(t *testing.T) {
	c, d, f := newFixture(t)
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectArchived(bg, f.Owner.ID, f.Project.ID, true); err != nil {
		t.Fatal(err)
	}
	snap := snapshot(t, d)
	_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-x"})
	fieldErr(t, err, "project", "Restore this project to add tickets.")
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{f.T2.ID}})
	fieldErr(t, err, "project", "Restore this project to add tickets.")
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Branch: new("other")})
	fieldErr(t, err, "project", "Restore this project to add tickets.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused change wrote")
	}
	if err := c.RemoveRun(bg, f.Owner.ID, w.ID); err != nil {
		t.Fatal(err)
	}
}

// W-R27: a run's tickets don't change while a merge approval on it is
// open; withdrawing it frees them.
func TestRunTicketsHeldByOpenMerge(t *testing.T) {
	c, d, f := newFixture(t)
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	m := askMerge(t, c, f, "run-w", f.T1.ID)
	snap := snapshot(t, d)
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{f.T2.ID}})
	fieldErr(t, err, "tickets", "Withdraw run-w's merge approval first.")
	_, err = c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Remove: []string{f.T1.ID}})
	fieldErr(t, err, "tickets", "Withdraw run-w's merge approval first.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused change wrote")
	}
	// No change is still no change.
	if _, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{f.T1.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := c.WithdrawDecision(bg, f.Owner.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateRun(bg, f.Owner.ID, w.ID, core.RunPatch{Add: []string{f.T2.ID}, Remove: []string{f.T1.ID}}); err != nil {
		t.Fatal(err)
	}
}

// W-R3, W-R24: an unmerged run is removed unless its merge approval is
// open; a merged one stays; its decisions keep the name.
func TestRemoveRun(t *testing.T) {
	c, d, f := newFixture(t)
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID, f.T2.ID}})
	if err != nil {
		t.Fatal(err)
	}
	m := askMerge(t, c, f, "run-w")
	err = c.RemoveRun(bg, f.Owner.ID, w.ID)
	fieldErr(t, err, "name", "Withdraw run-w's merge approval first.")
	if err := c.WithdrawDecision(bg, f.Owner.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	before := eventCount(t, d)
	if err := c.RemoveRun(bg, f.Owner.ID, w.ID); err != nil {
		t.Fatal(err)
	}
	if eventCount(t, d) != before+1 || lastKind(t, c) != core.EvRunRemoved {
		t.Fatal(lastKind(t, c))
	}
	if p := runPayload(t, c); p.RunID != w.ID || p.Name != "run-w" || !equalIDs(p.TicketIDs, f.T1.ID, f.T2.ID) {
		t.Fatalf("payload %+v", p)
	}
	if n := count(t, d, `SELECT count(*) FROM runs`) + count(t, d, `SELECT count(*) FROM run_tickets`); n != 0 {
		t.Fatalf("%d rows left", n)
	}
	if n := count(t, d, `SELECT count(*) FROM decisions WHERE run_id = 'run-w'`); n != 1 {
		t.Fatalf("decisions naming run-w: %d", n)
	}
	if err := c.RemoveRun(bg, f.Owner.ID, w.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("removed twice: %v", err)
	}
	// A later run of that name lists the decision again (W-R1).
	again, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w"})
	if err != nil {
		t.Fatal(err)
	}
	if ds, _ := d.RQ.ListRunDecisions(bg, gen.ListRunDecisionsParams{ProjectID: f.Project.ID, Name: "run-w"}); len(ds) != 1 {
		t.Fatalf("decisions %v", ds)
	}
	merge(t, c, again.ID)
	err = c.RemoveRun(bg, f.Owner.ID, again.ID)
	fieldErr(t, err, "name", "run-w is merged; it stays.")
}

// W-R24: a ticket in an unmerged run, or with a sub-ticket in one, stays
// in its project; once the run is merged it moves.
func TestMoveInUnmergedRunRefused(t *testing.T) {
	c, d, f := newFixture(t)
	sub, err := c.CreateTicket(bg, f.Owner.ID, f.Project.ID, core.TicketInput{Title: "Sub", ParentID: f.T2.ID})
	if err != nil {
		t.Fatal(err)
	}
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID, sub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	snap := snapshot(t, d)
	_, err = c.MoveTicketToProject(bg, f.Owner.ID, f.T1.ID, f.Other.ID, 0)
	fieldErr(t, err, "project", "VAQ-1 is in run-w; remove it from the run first.")
	_, err = c.MoveTicketToProject(bg, f.Owner.ID, f.T2.ID, f.Other.ID, 0)
	fieldErr(t, err, "project", "VAQ-3 is in run-w; remove it from the run first.")
	if !maps.Equal(snapshot(t, d), snap) {
		t.Fatal("a refused move wrote")
	}
	merge(t, c, w.ID)
	if _, err := c.MoveTicketToProject(bg, f.Owner.ID, f.T1.ID, f.Other.ID, 0); err != nil {
		t.Fatal(err)
	}
	// The merged run keeps it, by its key now.
	rows, err := d.RQ.ListRunTickets(bg, w.ID)
	if err != nil || len(rows) != 2 || rows[0].ProjectKey != "OTH" || rows[0].Number != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
}

// W-R24: deleting a project removes its runs, their tickets and their
// release pins, and a ticket of its in another project's run.
func TestDeleteProjectRemovesRuns(t *testing.T) {
	c, d, f := newFixture(t)
	w, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-w", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	merge(t, c, w.ID)
	rel, err := c.AskDecision(bg, f.Owner.ID, core.DecisionInput{
		ProjectID: f.Project.ID, TicketIDs: []string{f.T1.ID}, Kind: core.DecisionApproval, Subject: "release", Question: "Release?",
		Tag: "v1.0.0", Runs: []string{"run-w"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM release_runs WHERE decision_id = ? AND head = 'abc1234'`, rel.ID); n != 1 {
		t.Fatalf("%d release runs", n)
	}
	// OTH's run holds a VAQ ticket that moved there and back: a row of
	// another project's run naming one of VAQ's tickets.
	o, err := c.CreateRun(bg, f.Owner.ID, f.Other.ID, core.RunInput{Name: "run-o", TicketIDs: []string{f.O1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.DB.Exec(`INSERT INTO run_tickets (run_id, ticket_id, position, added_at) VALUES (?, ?, 9, 'x')`, o.ID, f.T2.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteProject(bg, f.Owner.ID, f.Project.ID, "VAQ"); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM runs`:         1,
		`SELECT count(*) FROM run_tickets`:  1,
		`SELECT count(*) FROM release_runs`: 0,
	} {
		if n := count(t, d, q); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
}

func equalIDs(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[string]bool{}
	for _, g := range got {
		seen[g] = true
	}
	for _, w := range want {
		if !seen[w] {
			return false
		}
	}
	return true
}

// VAQ-263: a merged run's ticket reopened joins a new run named -2 (a
// ticket's later runs), and the original name stays taken.
func TestCreateRunForReopenedTicket(t *testing.T) {
	c, d, f := newFixture(t)
	first, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "vaq-12", Branch: "vaq-12-x", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	merge(t, c, first.ID)
	if _, err := c.MoveTicket(bg, f.Owner.ID, f.T1.ID, statusOf(t, f, "todo").ID, "", ""); err != nil {
		t.Fatal(err)
	}
	_, err = c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "vaq-12", Branch: "vaq-12-y", TicketIDs: []string{f.T1.ID}})
	fieldErr(t, err, "name", "There's already a run called vaq-12.")
	second, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "vaq-12-2", Branch: "vaq-12-2-x", TicketIDs: []string{f.T1.ID}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.RQ.GetTicket(bg, f.T1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.StatusID != statusOf(t, f, "in_progress").ID {
		t.Fatalf("status %s", got.StatusID)
	}
	runs, err := d.RQ.ListTicketRuns(bg, []string{f.T1.ID})
	if err != nil || len(runs) != 1 || runs[0].Name != second.Name || runs[0].Merged != 0 {
		t.Fatalf("ticket runs %+v %v", runs, err)
	}
}
