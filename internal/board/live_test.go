package board_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// wed is a Wednesday noon; its week starts Monday 2026-11-23 00:00 UTC.
var wed = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

func (e *env) live(t *testing.T, projectID string) board.Live {
	t.Helper()
	l, err := board.LoadLive(ctx, e.d.RQ, nil, e.now, projectID)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// doneAt makes a done ticket in VAQ at the given instant.
func (e *env) doneAt(t *testing.T, at time.Time) {
	t.Helper()
	e.now = at
	e.ticket(t, core.TicketInput{Title: "Done " + at.Format(time.RFC3339), StatusID: e.st["Done"].ID})
}

// Review focus 1: the counts, on a Wednesday.
func TestLiveCounts(t *testing.T) {
	e := newEnv(t)
	e.now = wed
	a := statsProject(t, e, "AAA", false)
	b := statsProject(t, e, "BBB", true)
	z := statsProject(t, e, "ZZZ", true)
	if err := e.c.SetProjectArchived(ctx, e.owner.ID, z.ID, true); err != nil {
		t.Fatal(err)
	}
	e.doneAt(t, time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC))   // today
	e.doneAt(t, time.Date(2026, 11, 24, 23, 59, 0, 0, time.UTC)) // this week, not today
	e.doneAt(t, time.Date(2026, 11, 22, 23, 59, 0, 0, time.UTC)) // Sunday: last week
	e.ticket(t, core.TicketInput{Title: "Working", StatusID: e.st["In progress"].ID})
	e.now = wed
	if _, err := e.c.AskDecision(ctx, e.owner.ID, core.DecisionInput{ProjectID: a.ID, Kind: core.DecisionQuestion, Question: "Which?"}); err != nil {
		t.Fatal(err)
	}
	// An assumption (VAQ-345) waits on the trail: it counts nowhere here.
	assumed, err := e.c.AskDecision(ctx, e.owner.ID, core.DecisionInput{ProjectID: a.ID, Kind: core.DecisionQuestion, Question: "Assumed: SQLite.", Basis: core.BasisAssumed})
	if err != nil {
		t.Fatal(err)
	}

	l := e.live(t, "")
	if slices.ContainsFunc(l.Waiting, func(w board.WaitItem) bool { return w.Href == "/decisions/"+assumed.ID }) {
		t.Errorf("the assumption waits on Live: %+v", l.Waiting)
	}
	// statsProject: each has one ready, one in review, one done (created
	// at the clock, now Wednesday: done today and this week).
	flow := 1 + 1 + 1 // VAQ's In progress ticket; AAA and BBB's In review
	if c := l.Counts; c.InFlight != flow {
		t.Errorf("in flight %d, want %d", c.InFlight, flow)
	}
	// VAQ: 1 today, 1 this week more; AAA and BBB's Finished created Wed 12:00.
	if c := l.Counts; c.Today != 3 || c.Week != 4 {
		t.Errorf("today %d, week %d, want 3 and 4: %+v", c.Today, c.Week, c)
	}
	stats, err := board.LoadProjectStats(ctx, e.d.RQ, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := stats[e.p.ID].Ready + stats[a.ID].Ready + stats[b.ID].Ready; l.Counts.Ready != want {
		t.Errorf("ready %d, the projects page has %d", l.Counts.Ready, want)
	}
	// Waiting: the sidebar's badge, with the archived project left out;
	// the projects' shares sum to it.
	n, err := e.d.RQ.CountInbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if int64(l.Counts.Waiting) != n {
		t.Errorf("waiting %d, the sidebar badge %d", l.Counts.Waiting, n)
	}
	sum := 0
	for _, p := range []gen.Project{e.p, a, b} {
		sum += e.live(t, p.ID).Counts.Waiting
	}
	if sum != int(n) || n != 2 { // the question and BBB's review (AAA has the workflow off)
		t.Errorf("shares sum to %d, badge %d, want 2", sum, n)
	}
	if got := e.live(t, a.ID).Counts; got.Waiting != 1 || got.InFlight != 1 {
		t.Errorf("AAA: %+v", got)
	}
	if slices.ContainsFunc(l.Scope, func(s board.ScopeProject) bool { return s.Key == "ZZZ" }) {
		t.Errorf("the archived project is in the scope: %+v", l.Scope)
	}
	if got := e.live(t, a.ID).Scope; !slices.ContainsFunc(got, func(s board.ScopeProject) bool { return s.Key == "AAA" && s.Current }) {
		t.Errorf("scope %+v has no current AAA", got)
	}
}

// Monday: Sunday's 23:59 isn't this week.
func TestLiveWeekOnMonday(t *testing.T) {
	e := newEnv(t)
	mon := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	e.doneAt(t, time.Date(2026, 11, 22, 23, 59, 0, 0, time.UTC))
	e.doneAt(t, time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC))
	e.now = mon
	if c := e.live(t, "").Counts; c.Week != 1 || c.Today != 1 {
		t.Errorf("%+v", c)
	}
}

func TestCountReadyMatchesBoard(t *testing.T) {
	e := newEnv(t)
	a := statsProject(t, e, "AAA", false)
	b := statsProject(t, e, "BBB", true)
	got, err := board.CountReady(ctx, e.d.RQ, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []gen.Project{e.p, a, b} {
		p, _ := e.d.RQ.GetProject(ctx, p.ID)
		cols, _, err := board.LoadList(ctx, e.d.RQ, nil, p, e.owner, board.Filter{Priority: -1})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, c := range cols {
			for _, k := range c.Cards {
				if k.Ready {
					n++
				}
			}
		}
		if got[p.ID] != n {
			t.Errorf("%s: %d ready, the board has %d", p.Key, got[p.ID], n)
		}
	}
}

// Review focus 2: Working now's three kinds.
func TestLiveWorking(t *testing.T) {
	e := newEnv(t)
	n := wed
	tk := func(title string) gen.Ticket { return e.ticket(t, core.TicketInput{Title: title}) }
	codex, err := e.c.EnsureAgent(ctx, e.owner.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	claim := func(by string, id string, lease time.Duration, origin context.Context) {
		t.Helper()
		if _, err := e.c.Claim(origin, by, id, lease); err != nil {
			t.Fatal(err)
		}
	}
	bg := ctx
	lapsedB, lapsedA, again := tk("lapsed 61"), tk("lapsed 59"), tk("reclaimed")
	e.now = n.Add(-3 * time.Hour)
	claim(codex.ID, lapsedB.ID, time.Minute, bg)
	e.now = n.Add(-61 * time.Minute)
	if _, err := e.c.ExpireClaims(ctx); err != nil {
		t.Fatal(err)
	}
	claim(codex.ID, lapsedA.ID, time.Minute, bg)
	claim(codex.ID, again.ID, time.Minute, bg)
	e.now = n.Add(-59 * time.Minute)
	if _, err := e.c.ExpireClaims(ctx); err != nil {
		t.Fatal(err)
	}
	e.now = n.Add(-58 * time.Minute)
	claim(codex.ID, again.ID, 2*time.Hour, bg)
	// lapsedA lapses a second time within the hour: one row, the newer.
	e.now = n.Add(-57 * time.Minute)
	claim(codex.ID, lapsedA.ID, time.Minute, bg)
	e.now = n.Add(-56 * time.Minute)
	if _, err := e.c.ExpireClaims(ctx); err != nil {
		t.Fatal(err)
	}

	e.now = n.Add(-40 * time.Minute)
	quiet := e.session(t, "claude-2", core.SessionInput{})
	busy := e.session(t, "claude", core.SessionInput{})
	e.pass(t, 30*time.Minute, quiet, busy)
	one, two := tk("one"), tk("two")
	sctx := core.WithOrigin(ctx, core.Origin{SessionID: busy.ID})
	claim(busy.ActorID, one.ID, time.Hour, sctx)
	claim(busy.ActorID, two.ID, time.Hour, sctx)
	loose := tk("by the CLI")
	e.pass(t, 5*time.Minute, quiet, busy)
	claim(codex.ID, loose.ID, 2*time.Hour, bg)
	e.pass(t, 5*time.Minute, quiet, busy)
	if !e.now.Equal(n) {
		t.Fatalf("clock %v", e.now)
	}

	l := e.live(t, "")
	var names []string
	for _, s := range l.Sessions {
		names = append(names, s.Name)
		switch s.Name {
		case "claude-2":
			if s.State != board.NowQuietState || n.Sub(s.ActiveAt) != 40*time.Minute {
				t.Errorf("claude-2: %+v", s)
			}
		case "claude":
			if len(s.Claims) != 2 || s.State != board.NowWorking {
				t.Errorf("claude: %+v", s)
			}
		}
	}
	if !slices.Equal(names, []string{"claude-2", "claude"}) {
		t.Errorf("sessions %v", names)
	}
	var keys []string
	for _, c := range l.Loose {
		keys = append(keys, c.Key)
		if c.Agent != "codex" || c.Until.IsZero() || c.Since.IsZero() {
			t.Errorf("loose claim %+v", c)
		}
		switch c.Title {
		case "by the CLI":
			if c.Quiet || !c.Last.Equal(n.Add(-5*time.Minute)) {
				t.Errorf("%+v", c)
			}
		case "reclaimed":
			if !c.Quiet || !c.Since.Equal(n.Add(-58*time.Minute)) {
				t.Errorf("%+v", c)
			}
		default:
			t.Errorf("unexpected loose claim %+v", c)
		}
	}
	if len(keys) != 2 {
		t.Errorf("loose claims %v", keys)
	}
	if len(l.Lapses) != 1 || l.Lapses[0].Key != "VAQ-2" || l.Lapses[0].Agent != "codex" || !l.Lapses[0].At.Equal(n.Add(-56*time.Minute)) {
		t.Errorf("lapses %+v, want one row for VAQ-2, the newer lapse", l.Lapses)
	}
}

// Review focus 2 (scope): a project's Live shows only its own.
func TestLiveScope(t *testing.T) {
	e := newEnv(t)
	o, err := e.c.CreateProject(ctx, e.owner.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	s1 := e.session(t, "in-vaq", core.SessionInput{})
	s2 := e.session(t, "in-oth", core.SessionInput{})
	mine := e.ticket(t, core.TicketInput{Title: "mine"})
	theirs, err := e.c.CreateTicket(ctx, e.owner.ID, o.ID, core.TicketInput{Title: "theirs"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.Claim(core.WithOrigin(ctx, core.Origin{SessionID: s1.ID}), s1.ActorID, mine.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.Claim(core.WithOrigin(ctx, core.Origin{SessionID: s2.ID}), s2.ActorID, theirs.ID, 0); err != nil {
		t.Fatal(err)
	}
	cli, _ := e.c.EnsureAgent(ctx, e.owner.ID, "cli")
	lm, lt := e.ticket(t, core.TicketInput{Title: "loose mine"}), mustTicket(t, e, o.ID, "loose theirs")
	for _, id := range []string{lm.ID, lt.ID} {
		if _, err := e.c.Claim(ctx, cli.ID, id, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	all := e.live(t, "")
	if len(all.Sessions) != 2 || len(all.Loose) != 2 {
		t.Fatalf("all: %d sessions, %d loose", len(all.Sessions), len(all.Loose))
	}
	got := e.live(t, e.p.ID)
	if len(got.Sessions) != 1 || got.Sessions[0].Name != "in-vaq" || len(got.Loose) != 1 || got.Loose[0].Key != "VAQ-2" {
		t.Errorf("VAQ: %+v / %+v", got.Sessions, got.Loose)
	}
}

func mustTicket(t *testing.T, e *env, projectID, title string) gen.Ticket {
	t.Helper()
	tk, err := e.c.CreateTicket(ctx, e.owner.ID, projectID, core.TicketInput{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// W4, X-R16: a claim on a ticket in an unmerged run names it.
func TestLiveRuns(t *testing.T) {
	e := newEnv(t)
	s := e.session(t, "claude", core.SessionInput{})
	a, b, c := e.ticket(t, core.TicketInput{Title: "a"}), e.ticket(t, core.TicketInput{Title: "b"}), e.ticket(t, core.TicketInput{Title: "c"})
	for _, in := range []core.RunInput{{Name: "run-live", TicketIDs: []string{a.ID, b.ID}}, {Name: "run-done", TicketIDs: []string{c.ID}}} {
		if _, err := e.c.CreateRun(ctx, e.owner.ID, e.p.ID, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.d.W.ExecContext(ctx, `UPDATE runs SET merged_head = 'abc' WHERE name = 'run-done'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.Claim(core.WithOrigin(ctx, core.Origin{SessionID: s.ID}), s.ActorID, a.ID, 0); err != nil {
		t.Fatal(err)
	}
	cli, _ := e.c.EnsureAgent(ctx, e.owner.ID, "cli")
	for _, id := range []string{b.ID, c.ID} {
		if _, err := e.c.Claim(ctx, cli.ID, id, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	l := e.live(t, "")
	if len(l.Sessions) != 1 || l.Sessions[0].Runs["VAQ-1"] != "run-live" {
		t.Errorf("session runs %+v", l.Sessions)
	}
	runs := map[string]string{}
	for _, c := range l.Loose {
		runs[c.Key] = c.Run
	}
	if runs["VAQ-2"] != "run-live" || runs["VAQ-3"] != "" {
		t.Errorf("loose runs %v", runs)
	}
}

// Live reads in a fixed number of queries.
func TestLiveQueries(t *testing.T) {
	count := func(projects int) int {
		e := newEnv(t)
		cli, _ := e.c.EnsureAgent(ctx, e.owner.ID, "cli")
		for i := range projects {
			p := statsProject(t, e, fmt.Sprintf("P%d", i), i%2 == 1)
			s := e.session(t, fmt.Sprintf("agent-%d", i), core.SessionInput{})
			tk := mustTicket(t, e, p.ID, "claimed")
			if _, err := e.c.Claim(core.WithOrigin(ctx, core.Origin{SessionID: s.ID}), s.ActorID, tk.ID, 0); err != nil {
				t.Fatal(err)
			}
			lo := mustTicket(t, e, p.ID, "loose")
			if _, err := e.c.Claim(ctx, cli.ID, lo.ID, time.Hour); err != nil {
				t.Fatal(err)
			}
			if _, err := e.c.AskDecision(ctx, e.owner.ID, core.DecisionInput{ProjectID: p.ID, Kind: core.DecisionQuestion, Question: "Which?"}); err != nil {
				t.Fatal(err)
			}
		}
		cdb := &countingDB{DBTX: e.d.R}
		l, err := board.LoadLive(ctx, gen.New(cdb), nil, e.now, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(l.Sessions) != projects || len(l.Loose) != projects {
			t.Fatalf("%d sessions, %d loose for %d projects", len(l.Sessions), len(l.Loose), projects)
		}
		return cdb.n
	}
	two, six := count(2), count(6)
	if two != six {
		t.Fatalf("%d queries for 2 projects, %d for 6", two, six)
	}
}
