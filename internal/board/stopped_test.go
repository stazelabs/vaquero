package board_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

func (e *env) stopped(t *testing.T, git board.Branches) board.Stopped {
	t.Helper()
	st, err := board.LoadStopped(ctx, e.d.RQ, nil, e.p, e.owner, e.now, git)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func keysOf(ts []board.StoppedTicket) []string {
	var out []string
	for _, k := range ts {
		out = append(out, k.Key)
	}
	return out
}

// VAQ-346: an agent claimed a ticket, logged its work and its next line,
// and its session died mid-task. Days later, where it stopped reads it all
// from stored facts: the ticket in progress with its last entry and its
// next line (the stale claim and the dead session don't matter), the next
// ready tickets by priority, the open question (the assumption counted
// apart), and idle.
func TestStoppedAfterADeadSession(t *testing.T) {
	e := newEnv(t)
	inProgress := e.st["In progress"]
	if inProgress.ID == "" {
		t.Fatalf("no In progress status: %v", e.st)
	}
	agent, err := e.c.EnsureAgent(ctx, e.owner.ID, "claude")
	if err != nil {
		t.Fatal(err)
	}
	working := e.ticket(t, core.TicketInput{Title: "Import from CSV", StatusID: inProgress.ID}) // VAQ-1
	quiet := e.ticket(t, core.TicketInput{Title: "Quiet one", StatusID: inProgress.ID})         // VAQ-2
	e.ticket(t, core.TicketInput{Title: "Low", Priority: 4})                                    // VAQ-3
	e.ticket(t, core.TicketInput{Title: "Urgent", Priority: 1})                                 // VAQ-4
	e.ticket(t, core.TicketInput{Title: "None"})                                                // VAQ-5
	e.ticket(t, core.TicketInput{Title: "High", Priority: 2})                                   // VAQ-6
	e.ticket(t, core.TicketInput{Title: "Backlog", StatusID: e.st["Backlog"].ID})               // VAQ-7
	s := e.session(t, "claude", core.SessionInput{})
	if _, err := e.c.Claim(ctx, agent.ID, working.ID, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	inSession := core.WithOrigin(ctx, core.Origin{SessionID: s.ID})
	for _, w := range []struct{ kind, body string }{
		{"", "Read the **importer**."},
		{core.WorkLogNext, "Write the parser."},
		{"", "Parser done, dedupe not started.\n\nMore detail."},
		{core.WorkLogNext, "Dedupe, then VAQ-5."},
	} {
		e.now = e.now.Add(time.Minute)
		if _, err := e.c.AddWorkLogKind(inSession, agent.ID, working.ID, w.kind, w.body); err != nil {
			t.Fatal(err)
		}
	}
	e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: "Keep SQLite or move to Postgres?\nDetails.", Options: []core.Option{{Label: "SQLite"}, {Label: "Postgres"}}})
	e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: "Assumed: UTF-8 input.", Basis: core.BasisAssumed})
	logged := e.now

	st := e.stopped(t, nil)
	if st.Idle {
		t.Fatal("idle a minute after the last event")
	}
	e.now = logged.Add(board.IdleAfter - time.Second)
	if st = e.stopped(t, nil); st.Idle {
		t.Fatal("idle before three days")
	}
	e.now = logged.Add(board.IdleAfter)
	st = e.stopped(t, nil)
	if !st.Idle || st.LastEventAt != timefmt.Format(logged) {
		t.Fatalf("idle %v, last event %q", st.Idle, st.LastEventAt)
	}
	if got := keysOf(st.InProgress); !slices.Equal(got, []string{"VAQ-1", "VAQ-2"}) {
		t.Fatalf("in progress %v", got)
	}
	w := st.InProgress[0]
	if w.Title != "Import from CSV" || w.Last == nil || w.Last.Text != "Parser done, dedupe not started." || w.Last.By != "claude" {
		t.Fatalf("last entry %+v %+v", w, w.Last)
	}
	if w.NextLine == nil || w.NextLine.Text != "Dedupe, then VAQ-5." || w.NextLine.At != timefmt.Format(logged) {
		t.Fatalf("next line %+v", w.NextLine)
	}
	if q := st.InProgress[1]; q.Key != "VAQ-2" || q.Title != quiet.Title || q.Last != nil || q.NextLine != nil {
		t.Fatalf("quiet ticket %+v", q)
	}
	if got := keysOf(st.Next); !slices.Equal(got, []string{"VAQ-4", "VAQ-6", "VAQ-3"}) {
		t.Fatalf("next %v, want the ready queue's first three", got)
	}
	if st.Questions != 1 || st.Assumed != 1 || len(st.FirstQuestions) != 1 || st.FirstQuestions[0].Text != "Keep SQLite or move to Postgres?" {
		t.Fatalf("questions %d %+v, assumed %d", st.Questions, st.FirstQuestions, st.Assumed)
	}
	if len(st.Runs) != 0 {
		t.Fatalf("runs %+v", st.Runs)
	}
}

// A project's own creation is an event: a new project isn't idle, and
// one untouched for three days is.
func TestStoppedNewProject(t *testing.T) {
	e := newEnv(t)
	other, err := e.c.CreateProject(ctx, e.owner.ID, core.ProjectInput{Key: "EMP", Name: "Empty"})
	if err != nil {
		t.Fatal(err)
	}
	if _, idle, err := board.LastEvent(ctx, e.d.RQ, other, e.now); err != nil || idle {
		t.Fatalf("new: %v %v", idle, err)
	}
	if _, idle, err := board.LastEvent(ctx, e.d.RQ, other, e.now.Add(board.IdleAfter)); err != nil || !idle {
		t.Fatalf("three days on: %v %v", idle, err)
	}
}

// Where it stopped reads in a fixed number of queries however many
// in-progress tickets, entries, ready tickets, questions and runs.
func TestStoppedFixedQueries(t *testing.T) {
	count := func(n int) int {
		e := newEnv(t)
		agent, err := e.c.EnsureAgent(ctx, e.owner.ID, "claude")
		if err != nil {
			t.Fatal(err)
		}
		for i := range n {
			tk := e.ticket(t, core.TicketInput{Title: fmt.Sprint("W", i), StatusID: e.st["In progress"].ID})
			for j := range 3 {
				if _, err := e.c.AddWorkLogKind(ctx, agent.ID, tk.ID, []string{"", core.WorkLogNext}[j%2], fmt.Sprint("entry ", j)); err != nil {
					t.Fatal(err)
				}
			}
			e.ticket(t, core.TicketInput{Title: fmt.Sprint("R", i)})
			e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: fmt.Sprint("Q", i, "?"), Options: []core.Option{{Label: "Yes"}, {Label: "No"}}})
			e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: fmt.Sprint("A", i), Basis: core.BasisAssumed})
			if _, err := e.c.CreateRun(ctx, e.owner.ID, e.p.ID, core.RunInput{Name: fmt.Sprint("run-", i)}); err != nil {
				t.Fatal(err)
			}
		}
		cdb := &countingDB{DBTX: e.d.R}
		st, err := board.LoadStopped(ctx, gen.New(cdb), nil, e.p, e.owner, e.now, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(st.InProgress) != n || len(st.Runs) != n || st.Questions != int64(n) || st.Assumed != int64(n) {
			t.Fatalf("%d: %+v", n, st)
		}
		for _, k := range st.InProgress {
			if k.Last == nil || k.NextLine == nil {
				t.Fatalf("%+v", k)
			}
		}
		return cdb.n
	}
	if few, many := count(2), count(12); few != many {
		t.Fatalf("%d queries for 2, %d for 12", few, many)
	}
}

// An unmerged run shows the head its merge approval recorded and when;
// with the repo read, its commits past main, at the time read. A merged
// run isn't there.
func TestStoppedRuns(t *testing.T) {
	e := newEnv(t)
	e.c.Git = gitread.New()
	r := gittest.Repo(t)
	r.WriteCommit("a.md", "a\n", "first")
	r.Branch("run-g")
	r.WriteCommit("g.md", "g\n", "work")
	r.WriteCommit("g.md", "g2\n", "more work")
	r.Checkout("main")
	dir := r.Dir
	if _, err := e.c.UpdateProject(ctx, e.owner.ID, e.p.ID, core.ProjectPatch{RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.CreateRun(ctx, e.owner.ID, e.p.ID, core.RunInput{Name: "run-g"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.CreateRun(ctx, e.owner.ID, e.p.ID, core.RunInput{Name: "run-h", Branch: "gone"}); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Hour)
	e.ask(t, e.owner.ID, core.DecisionInput{RunID: "run-g", Kind: core.DecisionApproval, Subject: "merge", Question: "Merge run-g?"})
	asked := timefmt.Format(e.now)

	st := e.stopped(t, nil)
	if len(st.Runs) != 2 {
		t.Fatalf("%+v", st.Runs)
	}
	g, h := st.Runs[0], st.Runs[1]
	if g.Name != "run-g" || g.Branch != "run-g" || g.Head != r.Rev("run-g") || g.HeadAt != asked || g.AheadKnown || g.Problem != "" {
		t.Fatalf("without git: %+v", g)
	}
	if h.Name != "run-h" || h.Branch != "gone" || h.Head != "" || h.AheadKnown {
		t.Fatalf("without git: %+v", h)
	}

	repo, err := gitread.New().Open(ctx, dir, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Hour)
	st = e.stopped(t, repo)
	g, h = st.Runs[0], st.Runs[1]
	if !g.AheadKnown || g.Ahead != 2 || g.ReadAt != timefmt.Format(e.now) {
		t.Fatalf("with git: %+v", g)
	}
	if h.AheadKnown || h.Problem != "The branch isn't in the repository." {
		t.Fatalf("missing branch: %+v", h)
	}
}
