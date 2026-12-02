package board_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/gitread"
	"github.com/stazelabs/vaquero/internal/gitread/gittest"
)

// session starts a session for a new agent called name, at the clock now.
func (e *env) session(t *testing.T, name string, in core.SessionInput) gen.Session {
	t.Helper()
	a, err := e.c.EnsureAgent(ctx, e.owner.ID, name)
	if err != nil {
		t.Fatal(err)
	}
	s, err := e.c.StartSession(ctx, a.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return s.Session
}

func (e *env) touch(t *testing.T, s gen.Session, st core.SessionState) {
	t.Helper()
	if _, err := e.c.TouchSession(ctx, e.owner.ID, s.ID, st); err != nil {
		t.Fatal(err)
	}
}

func (e *env) loadNow(t *testing.T) []board.NowSession {
	t.Helper()
	ss, err := board.LoadNow(ctx, e.d.RQ, e.now)
	if err != nil {
		t.Fatal(err)
	}
	return ss
}

func (e *env) ask(t *testing.T, by string, in core.DecisionInput) gen.Decision {
	t.Helper()
	if in.ProjectID == "" {
		in.ProjectID = e.p.ID
	}
	d, err := e.c.AskDecision(ctx, by, in)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// pass moves the clock on by d, a minute at a time, touching each of ss
// (no change) on the way so it stays live.
func (e *env) pass(t *testing.T, d time.Duration, ss ...gen.Session) {
	t.Helper()
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(time.Minute)
		if e.now.After(end) {
			e.now = end
		}
		for _, s := range ss {
			e.touch(t, s, core.SessionState{})
		}
	}
}

func waitOn(ids ...string) core.SessionState {
	w := core.WaitingDecision
	return core.SessionState{Waiting: &w, WaitingOn: &ids}
}

func waitFor(kind string) core.SessionState {
	return core.SessionState{Waiting: &kind}
}

func byName(ss []board.NowSession) map[string]board.NowSession {
	m := map[string]board.NowSession{}
	for _, s := range ss {
		m[s.Name] = s
	}
	return m
}

func nowNames(ss []board.NowSession) []string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Name)
	}
	return out
}

// Each state as the design's table reads it (ruling Z-R4), a --ready-only
// wait included, which names no decision and so reads as working.
func TestNowStates(t *testing.T) {
	e := newEnv(t)
	tk := e.ticket(t, core.TicketInput{Title: "Plan the panel"})
	sd := e.session(t, "decider", core.SessionInput{Branch: "now-panel"})
	sq := e.session(t, "asker", core.SessionInput{})
	st := e.session(t, "termer", core.SessionInput{})
	sQuiet := e.session(t, "sleeper", core.SessionInput{})
	sw := e.session(t, "worker", core.SessionInput{})
	sr := e.session(t, "readier", core.SessionInput{})
	agent, _ := e.c.EnsureAgent(ctx, e.owner.ID, "decider")
	plan := e.ask(t, agent.ID, core.DecisionInput{TicketIDs: []string{tk.ID}, Kind: core.DecisionApproval, Subject: "plan", Question: "Approve the plan?"})
	long := strings.Repeat("Which way should the panel go when it grows? ", 3)
	q := e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: long, Options: []core.Option{{Label: "Left"}, {Label: "Right"}}})

	e.pass(t, 40*time.Minute, sd, sq, st, sQuiet, sw, sr)
	e.touch(t, sd, waitOn(plan.ID))
	e.touch(t, sq, waitOn(q.ID))
	e.touch(t, st, waitFor(core.WaitingPermission))
	e.touch(t, sQuiet, core.SessionState{})
	e.touch(t, sw, core.SessionState{Active: true})
	e.touch(t, sr, waitOn())
	w := core.WaitingDecision
	e.touch(t, sr, core.SessionState{Waiting: &w, Active: true}) // a --ready wait: decision, no ids

	got := byName(e.loadNow(t))
	if len(got) != 6 {
		t.Fatalf("got %d sessions, want 6: %v", len(got), got)
	}
	want := map[string]board.NowState{"decider": board.NowDecision, "asker": board.NowDecision, "termer": board.NowTerminal,
		"sleeper": board.NowQuietState, "worker": board.NowWorking, "readier": board.NowWorking}
	for name, state := range want {
		if got[name].State != state {
			t.Errorf("%s: state %q, want %q", name, got[name].State, state)
		}
	}
	d := got["decider"]
	if d.DecisionID != plan.ID || d.DecisionKind != "plan approval" || d.DecisionSubject != "VAQ-1" {
		t.Errorf("decider's decision = %q %q %q", d.DecisionID, d.DecisionKind, d.DecisionSubject)
	}
	if d.Ticket == nil || d.Ticket.Key != "VAQ-1" || d.Ticket.Title != "Plan the panel" || d.Ticket.Number != 1 || d.Ticket.ProjectKey != "VAQ" {
		t.Errorf("decider's ticket = %+v, want the decision's VAQ-1", d.Ticket)
	}
	if !reflect.DeepEqual(d.ProjectKeys, []string{"VAQ"}) || d.Branch != "now-panel" {
		t.Errorf("decider: projects %v branch %q", d.ProjectKeys, d.Branch)
	}
	if !d.WaitingSince.Equal(e.now) || !d.StartedAt.Equal(t0) {
		t.Errorf("decider: waiting since %v started %v", d.WaitingSince, d.StartedAt)
	}
	a := got["asker"]
	if a.DecisionKind != "question" || a.DecisionSubject != string([]rune(long)[:60]) {
		t.Errorf("asker's decision = %q %q, want the question cut to 60", a.DecisionKind, a.DecisionSubject)
	}
	if a.Ticket != nil || a.ProjectKeys != nil {
		t.Errorf("asker: ticket %+v projects %v, want none", a.Ticket, a.ProjectKeys)
	}
	if s := got["sleeper"]; !s.ActiveAt.Equal(t0) {
		t.Errorf("sleeper active at %v, want %v", s.ActiveAt, t0)
	}
	if got["termer"].DecisionID != "" || got["worker"].DecisionID != "" {
		t.Error("only a decision wait names a decision")
	}
}

// Review focus 1: a decision answered while a CLI wait is between repeats
// (waiting stays decision until the next wait sees it done) leaves
// "Waiting on you" on the next read.
func TestNowDecisionClearsOnAnswer(t *testing.T) {
	e := newEnv(t)
	s := e.session(t, "claude", core.SessionInput{})
	agent, _ := e.c.EnsureAgent(ctx, e.owner.ID, "claude")
	q := e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: "Ship it?", Options: []core.Option{{Label: "Yes"}, {Label: "No"}}})
	e.touch(t, s, waitOn(q.ID))
	if got := e.loadNow(t); got[0].State != board.NowDecision {
		t.Fatalf("state %q before the answer, want decision", got[0].State)
	}
	if _, err := e.c.AnswerDecision(ctx, e.owner.ID, q.ID, core.Answer{Option: "Yes"}); err != nil {
		t.Fatal(err)
	}
	got := e.loadNow(t)
	if got[0].State != board.NowWorking || got[0].DecisionID != "" {
		t.Fatalf("after the answer: state %q decision %q, want working and none", got[0].State, got[0].DecisionID)
	}
}

func TestNowOrder(t *testing.T) {
	e := newEnv(t)
	var all []gen.Session
	at := func(m int) { e.pass(t, t0.Add(time.Duration(m)*time.Minute).Sub(e.now), all...) }
	agent, _ := e.c.EnsureAgent(ctx, e.owner.ID, "asker")
	q1 := e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: "One?"})
	q2 := e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: "Two?"})
	start := func(m int, name string) gen.Session {
		at(m)
		s := e.session(t, name, core.SessionInput{})
		all = append(all, s)
		return s
	}
	start(0, "w-one")
	start(1, "w-two")
	start(2, "q-one")
	start(3, "q-two")
	t1 := start(4, "t-one")
	t2 := start(5, "t-two")
	d1 := start(6, "d-one")
	d2 := start(7, "d-two")
	at(10)
	e.touch(t, t2, waitFor(core.WaitingInput))
	at(11)
	e.touch(t, t1, waitFor(core.WaitingInput))
	at(12)
	e.touch(t, d2, waitOn(q2.ID))
	at(13)
	e.touch(t, d1, waitOn(q1.ID))
	at(40)
	for _, s := range all {
		if strings.HasPrefix(s.Name, "w-") {
			e.touch(t, s, core.SessionState{Active: true})
		}
	}
	want := []string{"d-two", "d-one", "t-two", "t-one", "q-one", "q-two", "w-one", "w-two"}
	if got := nowNames(e.loadNow(t)); !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// Review focus 3 and 4: two projects sharing a repo with a third, archived,
// on it too; and a claimed ticket moved to another project.
func TestNowProjects(t *testing.T) {
	e := newEnv(t)
	e.c.Git = gitread.New()
	r := gittest.Repo(t)
	r.WriteCommit("a.md", "a", "first")
	oth, err := e.c.CreateProject(ctx, e.owner.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	arc, err := e.c.CreateProject(ctx, e.owner.ID, core.ProjectInput{Key: "ARC", Name: "Archived"})
	if err != nil {
		t.Fatal(err)
	}
	var root string
	for _, p := range []gen.Project{e.p, oth, arc} {
		dir := r.Dir
		got, err := e.c.UpdateProject(ctx, e.owner.ID, p.ID, core.ProjectPatch{RepoPath: &dir})
		if err != nil {
			t.Fatal(err)
		}
		root = got.RepoPath
	}
	if err := e.c.SetProjectArchived(ctx, e.owner.ID, arc.ID, true); err != nil {
		t.Fatal(err)
	}
	e.session(t, "repo", core.SessionInput{RepoRoot: root, Worktree: root, Branch: "main"})
	mover := e.session(t, "mover", core.SessionInput{RepoRoot: root, Worktree: root})
	tk := e.ticket(t, core.TicketInput{Title: "Moves away"})
	claimed, err := e.c.Claim(core.WithOrigin(ctx, core.Origin{SessionID: mover.ID}), mover.ActorID, tk.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	ss := e.loadNow(t)
	got := byName(ss)
	if k := got["repo"].ProjectKeys; !reflect.DeepEqual(k, []string{"OTH", "VAQ"}) {
		t.Errorf("repo session's projects %v, want OTH and VAQ, never the archived ARC", k)
	}
	if m := got["mover"]; m.Ticket == nil || m.Ticket.Key != "VAQ-1" || !reflect.DeepEqual(m.ProjectKeys, []string{"VAQ"}) {
		t.Errorf("mover before the move: ticket %+v projects %v", m.Ticket, m.ProjectKeys)
	}
	if n := nowNames(board.NowFor(ss, "VAQ")); !reflect.DeepEqual(n, []string{"repo", "mover"}) && !reflect.DeepEqual(n, []string{"mover", "repo"}) {
		t.Errorf("NowFor(VAQ) = %v, want each session once", n)
	}
	if n := board.NowFor(ss, "ARC"); len(n) != 0 {
		t.Errorf("NowFor(ARC) = %v, want none", nowNames(n))
	}

	if _, err := e.c.MoveTicketToProject(ctx, e.owner.ID, tk.ID, oth.ID, claimed.Version); err != nil {
		t.Fatal(err)
	}
	m := byName(e.loadNow(t))["mover"]
	if m.Ticket == nil || m.Ticket.Key != "OTH-1" || m.Ticket.ProjectKey != "OTH" || !reflect.DeepEqual(m.ProjectKeys, []string{"OTH"}) {
		t.Errorf("mover after the move: ticket %+v projects %v, want OTH-1 in OTH", m.Ticket, m.ProjectKeys)
	}
	if m.Last == nil || m.Last.Kind != core.EvTicketClaimed || m.Last.TicketKey != "OTH-1" {
		t.Errorf("mover's last event %+v, want its claim, by the key now", m.Last)
	}
	if got["repo"].Last != nil {
		t.Errorf("repo session caused no event, got %+v", got["repo"].Last)
	}
}

// VAQ-233: a session claiming tickets in two projects shows on both their
// Focus pages, each project once, in the claims' order (by key).
func TestNowClaimsInTwoProjects(t *testing.T) {
	e := newEnv(t)
	oth, err := e.c.CreateProject(ctx, e.owner.ID, core.ProjectInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	s := e.session(t, "both", core.SessionInput{})
	sctx := core.WithOrigin(ctx, core.Origin{SessionID: s.ID})
	claim := func(projectID, title string) {
		t.Helper()
		tk, err := e.c.CreateTicket(ctx, e.owner.ID, projectID, core.TicketInput{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.Claim(sctx, s.ActorID, tk.ID, 0); err != nil {
			t.Fatal(err)
		}
	}
	claim(e.p.ID, "Here")
	claim(oth.ID, "There")
	claim(oth.ID, "There too")
	ss := e.loadNow(t)
	b := byName(ss)["both"]
	if !reflect.DeepEqual(b.ProjectKeys, []string{"OTH", "VAQ"}) || !reflect.DeepEqual(b.Claims, []string{"OTH-1", "OTH-2", "VAQ-1"}) {
		t.Fatalf("projects %v claims %v, want OTH and VAQ", b.ProjectKeys, b.Claims)
	}
	for _, key := range []string{"VAQ", "OTH"} {
		if n := nowNames(board.NowFor(ss, key)); !reflect.DeepEqual(n, []string{"both"}) {
			t.Errorf("NowFor(%s) = %v", key, n)
		}
	}
}

// LoadNow reads the same number of queries for any number of sessions.
func TestNowFixedReads(t *testing.T) {
	count := func(n int) int {
		e := newEnv(t)
		for i := range n {
			s := e.session(t, "agent-"+string(rune('a'+i)), core.SessionInput{RepoRoot: "/repo/x"})
			tk := e.ticket(t, core.TicketInput{Title: "Work"})
			if _, err := e.c.Claim(core.WithOrigin(ctx, core.Origin{SessionID: s.ID}), s.ActorID, tk.ID, 0); err != nil {
				t.Fatal(err)
			}
			q := e.ask(t, s.ActorID, core.DecisionInput{TicketIDs: []string{tk.ID}, Kind: core.DecisionQuestion, Question: "Go?"})
			e.touch(t, s, waitOn(q.ID))
		}
		cdb := &countingDB{DBTX: e.d.R}
		ss, err := board.LoadNow(ctx, gen.New(cdb), e.now)
		if err != nil {
			t.Fatal(err)
		}
		if len(ss) != n {
			t.Fatalf("%d sessions, want %d", len(ss), n)
		}
		return cdb.n
	}
	if n := count(0); n != 1 {
		t.Errorf("%d queries with no session, want 1", n)
	}
	one, six := count(1), count(6)
	if one != six {
		t.Fatalf("%d queries for 1 session, %d for 6", one, six)
	}
	// Sessions, claims, their runs, decisions, repo projects, last events, last work
	// log entries.
	if six > 7 {
		t.Fatalf("%d queries, want at most 7", six)
	}
}

func TestNowLeavesOutLapsed(t *testing.T) {
	e := newEnv(t)
	gone := e.session(t, "gone", core.SessionInput{})
	kept := e.session(t, "kept", core.SessionInput{})
	ended := e.session(t, "ended", core.SessionInput{})
	if err := e.c.EndSession(ctx, e.owner.ID, ended.ID); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	e.touch(t, kept, core.SessionState{})
	e.now = e.now.Add(core.SessionLapse - time.Minute + time.Second)
	_ = gone
	if got := nowNames(e.loadNow(t)); !reflect.DeepEqual(got, []string{"kept"}) {
		t.Fatalf("Now lists %v, want only kept", got)
	}
}

// Line 2 (V-R11): the session's newest work log entry stands in for its
// doing line when the entry is newer than the session's last change; an
// older entry leaves the doing line.
func TestNowLineTwoPrefersNewerWorkLog(t *testing.T) {
	e := newEnv(t)
	s := e.session(t, "claude", core.SessionInput{})
	tk := e.ticket(t, core.TicketInput{Title: "Work"})
	doing := func(text string) {
		e.touch(t, s, core.SessionState{Doing: &text})
	}
	logWork := func(body string) {
		if _, err := e.c.AddWorkLog(core.WithOrigin(ctx, core.Origin{SessionID: s.ID}), s.ActorID, tk.ID, body); err != nil {
			t.Fatal(err)
		}
	}
	doing("reading the spec")
	if line := byName(e.loadNow(t))["claude"].DoingLine(); line != "reading the spec" {
		t.Fatalf("no entry: line 2 reads %q, want the doing line", line)
	}
	e.pass(t, time.Minute, s)
	logWork("e2e green, opening for review\n\nThe rest of the entry.")
	got := byName(e.loadNow(t))["claude"]
	if got.LastWork == nil || got.LastWork.Text != "e2e green, opening for review" {
		t.Fatalf("LastWork = %+v, want the entry's first line", got.LastWork)
	}
	if line := got.DoingLine(); line != "e2e green, opening for review" {
		t.Fatalf("a newer entry: line 2 reads %q, want the entry", line)
	}
	e.pass(t, time.Minute, s)
	doing("writing the docs")
	if line := byName(e.loadNow(t))["claude"].DoingLine(); line != "writing the docs" {
		t.Fatalf("an older entry: line 2 reads %q, want the doing line", line)
	}
}

// VAQ-345: an assumption is nothing to wait on: a session whose last wait
// named only one isn't waiting on the owner.
func TestNowAssumptionIsNoDecision(t *testing.T) {
	e := newEnv(t)
	s := e.session(t, "claude", core.SessionInput{})
	agent, _ := e.c.EnsureAgent(ctx, e.owner.ID, "claude")
	q := e.ask(t, agent.ID, core.DecisionInput{Kind: core.DecisionQuestion, Question: "Assumed: SQLite.", Basis: core.BasisAssumed})
	e.touch(t, s, waitOn(q.ID))
	if got := e.loadNow(t); got[0].State == board.NowDecision {
		t.Fatalf("state %q: an assumption is waited on", got[0].State)
	}
}
