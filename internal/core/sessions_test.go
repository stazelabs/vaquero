package core_test

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

func init() {
	// EndSession and ExpireSessions need a session first, which is an event
	// of its own: opSetup starts it before the counts.
	withSession := func(t *testing.T, c *core.Core, f *fixture) {
		t.Helper()
		f.Session = startSession(t, c, f.Owner.ID, core.SessionInput{Harness: "claude-code/2.1.3"}).Session
	}
	opSetup["EndSession"] = withSession
	opSetup["ExpireSessions"] = func(t *testing.T, c *core.Core, f *fixture) {
		withSession(t, c, f)
		c.Now = func() time.Time { return start.Add(core.SessionLapse) }
	}
	lateFail["ExpireSessions"] = func(c *core.Core, f fixture, snap func()) error {
		snap()
		_, err := c.ExpireSessions(bg)
		return err
	}
	ops = append(ops,
		coreOp{"StartSession",
			func(c *core.Core, f fixture) error {
				_, err := c.StartSession(bg, f.Owner.ID, core.SessionInput{Harness: "claude-code/2.1.3", Worktree: "/src/vaquero", Branch: "main"})
				return err
			},
			func(c *core.Core, f fixture) error {
				_, err := c.StartSession(bg, f.Owner.ID, core.SessionInput{Worktree: "relative/path"})
				return err
			}},
		coreOp{"EndSession",
			func(c *core.Core, f fixture) error { return c.EndSession(bg, f.Owner.ID, f.Session.ID) },
			func(c *core.Core, f fixture) error { return c.EndSession(bg, f.Owner.ID, "no-such-session") }},
		coreOp{"ExpireSessions",
			func(c *core.Core, f fixture) error { _, err := c.ExpireSessions(bg); return err },
			func(c *core.Core, f fixture) error {
				ctx, cancel := context.WithCancel(bg)
				cancel()
				_, err := c.ExpireSessions(ctx)
				return err
			}},
		// TouchSession is exempt: it writes no event (ruling Y-R4),
		// TestTouchSessionWritesNoEvent.
	)
}

func startSession(t *testing.T, c *core.Core, by string, in core.SessionInput) core.StartedSession {
	t.Helper()
	s, err := c.StartSession(bg, by, in)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func session(t *testing.T, d dbtest.DB, id string) gen.Session {
	t.Helper()
	s, err := d.RQ.GetSession(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// newestEvent is the newest event's kind, actor, project and payload.
func newestEvent(t *testing.T, c *core.Core) (kind, actor, project, payload string) {
	t.Helper()
	var p *string
	if err := c.DB.QueryRow(`SELECT kind, actor_id, project_id, payload FROM events ORDER BY seq DESC LIMIT 1`).Scan(&kind, &actor, &p, &payload); err != nil {
		t.Fatal(err)
	}
	if p != nil {
		project = *p
	}
	return
}

// Ruling Y-R3: a session is named after its agent, then -2, -3… while
// another live session holds the plain name; an ended one frees its name.
func TestStartSessionNamesAfterTheAgent(t *testing.T) {
	c, _, f := newFixture(t)
	claude := agent(t, c, f.Owner, "claude")
	a := startSession(t, c, claude.ID, core.SessionInput{Harness: "claude-code/2.1.3", Model: "claude-opus-5-5", HarnessPID: 4242})
	b := startSession(t, c, claude.ID, core.SessionInput{})
	if a.Session.Name != "claude" || b.Session.Name != "claude-2" {
		t.Fatalf("names %q, %q; want claude, claude-2", a.Session.Name, b.Session.Name)
	}
	s := a.Session
	if s.ActorID != claude.ID || s.Harness != "claude-code/2.1.3" || s.Model != "claude-opus-5-5" || s.HarnessPid != 4242 ||
		s.StartedAt != timefmt.Format(start) || s.SeenAt != s.StartedAt || s.ChangedAt != s.StartedAt || s.EndedAt.Valid {
		t.Fatalf("session %+v", s)
	}
	kind, actor, project, payload := newestEvent(t, c)
	if kind != core.EvSessionStarted || actor != claude.ID || project != "" || !strings.Contains(payload, `"name":"claude-2"`) {
		t.Fatalf("event %s by %s in %q: %s", kind, actor, project, payload)
	}
	// Another agent's live session doesn't hold this agent's name.
	codex := agent(t, c, f.Owner, "codex")
	if got := startSession(t, c, codex.ID, core.SessionInput{}).Session.Name; got != "codex" {
		t.Fatalf("codex's session is %q", got)
	}
	if err := c.EndSession(bg, claude.ID, a.Session.ID); err != nil {
		t.Fatal(err)
	}
	if got := startSession(t, c, claude.ID, core.SessionInput{}).Session.Name; got != "claude" {
		t.Fatalf("after claude ended, the next is %q", got)
	}
	if got := startSession(t, c, claude.ID, core.SessionInput{}).Session.Name; got != "claude-3" {
		t.Fatalf("with claude and claude-2 live, the next is %q", got)
	}
}

// A name another live session took as its own suffix is skipped too: an
// agent called claude-2 holds claude-2, so claude's second session is
// claude-3.
func TestStartSessionSkipsANameAnotherAgentHolds(t *testing.T) {
	c, _, f := newFixture(t)
	claude := agent(t, c, f.Owner, "claude")
	other := agent(t, c, f.Owner, "claude-2")
	startSession(t, c, other.ID, core.SessionInput{})
	startSession(t, c, claude.ID, core.SessionInput{})
	if got := startSession(t, c, claude.ID, core.SessionInput{}).Session.Name; got != "claude-3" {
		t.Fatalf("got %q, want claude-3", got)
	}
}

func TestStartSessionFindsItsProject(t *testing.T) {
	c, d, f := newFixture(t)
	if _, err := c.DB.Exec(`UPDATE projects SET repo_path = '/src/vaquero' WHERE id = ?`, f.Project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DB.Exec(`UPDATE projects SET repo_path = '/src/other', archived_at = 'x' WHERE id = ?`, f.Other.ID); err != nil {
		t.Fatal(err)
	}
	s := startSession(t, c, f.Owner.ID, core.SessionInput{RepoRoot: "/src/vaquero/", Worktree: "/src/vaquero/.claude/worktrees/run-y/", Branch: "run-y"}).Session
	if s.ProjectID.String != f.Project.ID || s.RepoRoot != "/src/vaquero" || s.Worktree != "/src/vaquero/.claude/worktrees/run-y" {
		t.Fatalf("session %+v", s)
	}
	kind, _, project, payload := newestEvent(t, c)
	if kind != core.EvSessionStarted || project != f.Project.ID ||
		!strings.Contains(payload, `"branch":"run-y"`) || !strings.Contains(payload, `"worktree":"/src/vaquero/.claude/worktrees/run-y"`) {
		t.Fatalf("event %s in %q: %s", kind, project, payload)
	}
	// An archived project's repo, or one no project has, names none.
	for _, root := range []string{"/src/other", "/src/nowhere", ""} {
		if s := startSession(t, c, f.Owner.ID, core.SessionInput{RepoRoot: root}).Session; s.ProjectID.Valid {
			t.Errorf("repo root %q: project %s", root, s.ProjectID.String)
		}
	}
	// Deleting the project keeps the session, with no project.
	if err := c.DeleteProject(bg, f.Owner.ID, f.Project.ID, "VAQ"); err != nil {
		t.Fatal(err)
	}
	if got := session(t, d, s.ID); got.ProjectID.Valid || got.EndedAt.Valid {
		t.Fatalf("after the project's delete: %+v", got)
	}
}

// Ruling Y-R9: a start reports the other live sessions in its worktree or
// on its branch of the same repo, and refuses nothing.
func TestStartSessionReportsShared(t *testing.T) {
	c, _, f := newFixture(t)
	claude := agent(t, c, f.Owner, "claude")
	codex := agent(t, c, f.Owner, "codex")
	first := startSession(t, c, claude.ID, core.SessionInput{RepoRoot: "/src/v", Worktree: "/src/v", Branch: "main"})
	if len(first.Shared) != 0 {
		t.Fatalf("first session shares with %v", first.Shared)
	}
	// Same worktree (another agent), then same repo and branch elsewhere.
	same := startSession(t, c, codex.ID, core.SessionInput{RepoRoot: "/src/v", Worktree: "/src/v", Branch: "main"})
	if want := []core.SharedSession{{Name: "claude", Branch: "main", Worktree: "/src/v"}}; !equalShared(same.Shared, want) {
		t.Fatalf("same worktree: %v, want %v", same.Shared, want)
	}
	branch := startSession(t, c, claude.ID, core.SessionInput{RepoRoot: "/src/v", Worktree: "/src/v-2", Branch: "main"})
	if want := []core.SharedSession{{Name: "claude", Branch: "main", Worktree: "/src/v"}, {Name: "codex", Branch: "main", Worktree: "/src/v"}}; !equalShared(branch.Shared, want) {
		t.Fatalf("same branch: %v, want %v", branch.Shared, want)
	}
	// Another branch in another worktree, the same branch name in another
	// repo, and no branch or worktree at all share nothing.
	for _, in := range []core.SessionInput{
		{RepoRoot: "/src/v", Worktree: "/src/v-3", Branch: "run-y"},
		{RepoRoot: "/src/w", Worktree: "/src/w", Branch: "main"},
		{RepoRoot: "/src/v"},
	} {
		if s := startSession(t, c, claude.ID, in); len(s.Shared) != 0 {
			t.Errorf("%+v shares with %v", in, s.Shared)
		}
	}
	// An ended session shares nothing.
	if err := c.EndSession(bg, claude.ID, first.Session.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.EndSession(bg, claude.ID, branch.Session.ID); err != nil {
		t.Fatal(err)
	}
	if s := startSession(t, c, claude.ID, core.SessionInput{RepoRoot: "/src/v", Worktree: "/src/v-4", Branch: "main"}); !equalShared(s.Shared, []core.SharedSession{{Name: "codex", Branch: "main", Worktree: "/src/v"}}) {
		t.Fatalf("after ends: %v", s.Shared)
	}
}

func equalShared(a, b []core.SharedSession) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Branch != b[i].Branch || a[i].Worktree != b[i].Worktree {
			return false
		}
	}
	return true
}

func TestStartSessionRefusals(t *testing.T) {
	c, d, f := newFixture(t)
	snap := snapshot(t, d)
	for field, in := range map[string]core.SessionInput{
		"worktree":    {Worktree: "relative"},
		"repo_root":   {RepoRoot: "src/v"},
		"branch":      {Branch: "main\x00"},
		"harness":     {Harness: "claude\x1b[31m"},
		"model":       {Model: "m\x7f"},
		"harness_pid": {HarnessPID: -1},
	} {
		_, err := c.StartSession(bg, f.Owner.ID, in)
		var inv *core.Invalid
		if !errors.As(err, &inv) || inv.Fields[field] == "" {
			t.Errorf("%s: %v", field, err)
		}
	}
	if _, err := c.StartSession(bg, "no-such-actor", core.SessionInput{}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("missing actor: %v", err)
	}
	if got := snapshot(t, d); len(got) != len(snap) || got["sessions"] != 0 {
		t.Fatalf("refusals wrote sessions: %v", got)
	}
	// Harness and model are cut, as an origin's fields are.
	long := strings.Repeat("h", 200)
	s := startSession(t, c, f.Owner.ID, core.SessionInput{Harness: long, Model: long}).Session
	if len(s.Harness) != core.MaxOriginField || len(s.Model) != core.MaxOriginField {
		t.Fatalf("harness %d, model %d characters", len(s.Harness), len(s.Model))
	}
}

// Ruling Y-R4: a touch writes no event. It always moves seen_at, and
// changed_at only when waiting, waiting_on or doing changes.
func TestTouchSessionWritesNoEvent(t *testing.T) {
	c, d, f := newFixture(t)
	k := newClock(c)
	claude := agent(t, c, f.Owner, "claude")
	s := startSession(t, c, claude.ID, core.SessionInput{}).Session
	before := eventCount(t, d)

	k.add(30 * time.Second)
	got, err := c.TouchSession(bg, claude.ID, s.ID, core.SessionState{})
	if err != nil {
		t.Fatal(err)
	}
	if got.SeenAt != timefmt.Format(k.t) || got.ChangedAt != s.ChangedAt {
		t.Fatalf("bare touch: seen %s changed %s", got.SeenAt, got.ChangedAt)
	}

	k.add(10 * time.Second)
	waiting, doing := core.WaitingDecision, "Waiting on the plan approval"
	ids := []string{"01jd0000000000000000000000", "01JD0000000000000000000001"}
	got, err = c.TouchSession(bg, claude.ID, s.ID, core.SessionState{Waiting: &waiting, WaitingOn: &ids, Doing: &doing})
	if err != nil {
		t.Fatal(err)
	}
	if got.Waiting != "decision" || got.WaitingOn != `["01JD0000000000000000000000","01JD0000000000000000000001"]` ||
		got.Doing != doing || got.ChangedAt != timefmt.Format(k.t) {
		t.Fatalf("touch with state: %+v", got)
	}
	changed := got.ChangedAt

	// The same state again changes nothing but seen_at.
	k.add(10 * time.Second)
	if got, err = c.TouchSession(bg, claude.ID, s.ID, core.SessionState{Waiting: &waiting, WaitingOn: &ids, Doing: &doing}); err != nil {
		t.Fatal(err)
	}
	if got.ChangedAt != changed || got.SeenAt != timefmt.Format(k.t) {
		t.Fatalf("unchanged state moved changed_at: %+v", got)
	}

	// Clearing: an empty waiting, no ids, no doing.
	none, noIDs, blank := "", []string{}, ""
	if got, err = c.TouchSession(bg, claude.ID, s.ID, core.SessionState{Waiting: &none, WaitingOn: &noIDs, Doing: &blank}); err != nil {
		t.Fatal(err)
	}
	if got.Waiting != "" || got.WaitingOn != "" || got.Doing != "" {
		t.Fatalf("cleared: %+v", got)
	}

	// The owner may touch an agent's session.
	if _, err := c.TouchSession(bg, f.Owner.ID, s.ID, core.SessionState{}); err != nil {
		t.Fatalf("owner's touch: %v", err)
	}
	if n := eventCount(t, d); n != before {
		t.Fatalf("touches wrote %d events", n-before)
	}

	// Refusals write nothing.
	snap := snapshot(t, d)
	bad, long, badIDs, ctl := "busy", strings.Repeat("é", core.MaxSessionDoing+1), []string{"not-an-id"}, "a\x00b"
	for name, st := range map[string]core.SessionState{
		"waiting":    {Waiting: &bad},
		"doing":      {Doing: &long},
		"waiting_on": {WaitingOn: &badIDs},
		"control":    {Doing: &ctl},
	} {
		var inv *core.Invalid
		if _, err := c.TouchSession(bg, claude.ID, s.ID, st); !errors.As(err, &inv) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := snapshot(t, d); !maps.Equal(got, snap) {
		t.Fatal("refused touches changed rows")
	}
	codex := agent(t, c, f.Owner, "codex")
	snap = snapshot(t, d)
	if _, err := c.TouchSession(bg, codex.ID, s.ID, core.SessionState{}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("another agent's touch: %v", err)
	}
	if _, err := c.TouchSession(bg, claude.ID, "no-such-session", core.SessionState{}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("missing session: %v", err)
	}
	if got := snapshot(t, d); got["sessions#"] != snap["sessions#"] {
		t.Fatal("refused touches changed the session")
	}

	// A session past its lapse, swept or not, can't be touched back to
	// life: it starts again instead.
	k.add(core.SessionLapse)
	if _, err := c.TouchSession(bg, claude.ID, s.ID, core.SessionState{}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("lapsed session's touch: %v", err)
	}
	if err := c.EndSession(bg, claude.ID, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TouchSession(bg, claude.ID, s.ID, core.SessionState{}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("ended session's touch: %v", err)
	}
}

// Run Y final review: the harness's own session id is recorded once, by a
// touch that names it, and never changes after; recording it writes no
// event and doesn't move changed_at.
func TestTouchSessionRecordsTheHarnessSessionOnce(t *testing.T) {
	c, d, f := newFixture(t)
	claude := agent(t, c, f.Owner, "claude")
	s := startSession(t, c, claude.ID, core.SessionInput{}).Session
	before := eventCount(t, d)
	a, b := "a", "b"
	got, err := c.TouchSession(bg, f.Owner.ID, s.ID, core.SessionState{HarnessSession: &a})
	if err != nil {
		t.Fatal(err)
	}
	if got.HarnessSession != "a" || session(t, d, s.ID).HarnessSession != "a" || got.ChangedAt != s.ChangedAt {
		t.Fatalf("recorded: %+v", got)
	}
	if got, err = c.TouchSession(bg, claude.ID, s.ID, core.SessionState{HarnessSession: &b}); err != nil || got.HarnessSession != "a" {
		t.Fatalf("overwritten: %+v %v", got, err)
	}
	if n := eventCount(t, d); n != before {
		t.Fatalf("wrote %d events", n-before)
	}
	ctl, long := "a\nb", strings.Repeat("x", core.MaxHarnessSession+1)
	for _, v := range []string{ctl, long} {
		var inv *core.Invalid
		if _, err := c.TouchSession(bg, claude.ID, s.ID, core.SessionState{HarnessSession: &v}); !errors.As(err, &inv) {
			t.Errorf("%q: %v", v, err)
		}
	}
}

// Run Y final review: KeepDecision (a hook's touch) leaves a decision wait
// as it is while it names an open decision (VAQ-233), and changes any
// other.
func TestTouchSessionKeepsADecisionWait(t *testing.T) {
	c, _, f := newFixture(t)
	claude := agent(t, c, f.Owner, "claude")
	q, err := c.AskDecision(bg, claude.ID, core.DecisionInput{ProjectID: f.Project.ID, Kind: core.DecisionQuestion,
		Question: "Which way?", Options: []core.Option{{Label: "Left"}, {Label: "Right"}}})
	if err != nil {
		t.Fatal(err)
	}
	s := startSession(t, c, claude.ID, core.SessionInput{}).Session
	touch := func(st core.SessionState) gen.Session {
		t.Helper()
		got, err := c.TouchSession(bg, claude.ID, s.ID, st)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	decision, input, none := core.WaitingDecision, core.WaitingInput, ""
	ids, noIDs := []string{q.ID}, []string{}
	touch(core.SessionState{Waiting: &decision, WaitingOn: &ids})
	for _, w := range []*string{&input, &none} {
		if got := touch(core.SessionState{Waiting: w, WaitingOn: &noIDs, KeepDecision: true}); got.Waiting != "decision" || got.WaitingOn == "" {
			t.Fatalf("kept: %+v", got)
		}
	}
	// Answered, the mark is stale: a hook's state shows, ids and all gone.
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "Left"}); err != nil {
		t.Fatal(err)
	}
	if got := touch(core.SessionState{Waiting: &input, KeepDecision: true}); got.Waiting != "input" || got.WaitingOn != "" {
		t.Fatalf("stale: %+v", got)
	}
	// A decision mark naming nothing (a wait on a ticket alone) isn't kept.
	touch(core.SessionState{Waiting: &decision, WaitingOn: &noIDs})
	if got := touch(core.SessionState{Waiting: &input, KeepDecision: true}); got.Waiting != "input" {
		t.Fatalf("no ids: %+v", got)
	}
	touch(core.SessionState{Waiting: &decision, WaitingOn: &ids})
	if got := touch(core.SessionState{Waiting: &none, KeepDecision: true}); got.Waiting != "" {
		t.Fatalf("answered ids: %+v", got)
	}
	if got := touch(core.SessionState{Waiting: &input, WaitingOn: &noIDs}); got.Waiting != "input" || got.WaitingOn != "" {
		t.Fatalf("a wait's own touch: %+v", got)
	}
	if got := touch(core.SessionState{Waiting: &none, KeepDecision: true}); got.Waiting != "" {
		t.Fatalf("not a decision: %+v", got)
	}
}

func TestEndSessionOnce(t *testing.T) {
	c, d, f := newFixture(t)
	claude := agent(t, c, f.Owner, "claude")
	s := startSession(t, c, claude.ID, core.SessionInput{Branch: "main"}).Session
	before := eventCount(t, d)
	if err := c.EndSession(bg, claude.ID, s.ID); err != nil {
		t.Fatal(err)
	}
	kind, actor, _, payload := newestEvent(t, c)
	if kind != core.EvSessionEnded || actor != claude.ID || !strings.Contains(payload, `"session_id":"`+s.ID+`"`) || !strings.Contains(payload, `"branch":"main"`) {
		t.Fatalf("event %s by %s: %s", kind, actor, payload)
	}
	if got := session(t, d, s.ID); got.EndedAt.String != timefmt.Format(start) {
		t.Fatalf("ended_at %v", got.EndedAt)
	}
	// Ending it again writes nothing and isn't an error.
	if err := c.EndSession(bg, claude.ID, s.ID); err != nil {
		t.Fatal(err)
	}
	if n := eventCount(t, d); n != before+1 {
		t.Fatalf("%d events for one end", n-before)
	}
	// Another agent can't end it; the owner can.
	other := startSession(t, c, claude.ID, core.SessionInput{}).Session
	codex := agent(t, c, f.Owner, "codex")
	if err := c.EndSession(bg, codex.ID, other.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("another agent's end: %v", err)
	}
	if err := c.EndSession(bg, f.Owner.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, actor, _, _ := newestEvent(t, c); actor != f.Owner.ID {
		t.Fatalf("the owner's end is by %s", actor)
	}
}

// A session lapses after SessionLapse without a touch, on the fixed clock,
// one session.lapsed event each, by the session's agent.
func TestExpireSessionsAfterTwoMinutes(t *testing.T) {
	c, d, f := newFixture(t)
	k := newClock(c)
	claude := agent(t, c, f.Owner, "claude")
	codex := agent(t, c, f.Owner, "codex")
	a := startSession(t, c, claude.ID, core.SessionInput{}).Session
	b := startSession(t, c, codex.ID, core.SessionInput{}).Session
	kept := startSession(t, c, claude.ID, core.SessionInput{}).Session
	before := eventCount(t, d)

	k.add(core.SessionLapse - time.Second)
	if _, err := c.TouchSession(bg, claude.ID, kept.ID, core.SessionState{}); err != nil {
		t.Fatal(err)
	}
	if n, err := c.ExpireSessions(bg); err != nil || n != 0 {
		t.Fatalf("at 1m59s: %d lapsed, %v", n, err)
	}
	k.add(time.Second)
	n, err := c.ExpireSessions(bg)
	if err != nil || n != 2 {
		t.Fatalf("at 2m: %d lapsed, %v", n, err)
	}
	if got := eventCount(t, d) - before; got != 2 {
		t.Fatalf("%d events for two lapses", got)
	}
	rows, err := c.DB.Query(`SELECT actor_id, json_extract(payload, '$.session_id') FROM events WHERE kind = ? ORDER BY seq`, core.EvSessionLapsed)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var actor, id string
		if err := rows.Scan(&actor, &id); err != nil {
			t.Fatal(err)
		}
		got = append(got, actor+" "+id)
	}
	rows.Close()
	if len(got) != 2 || got[0] != claude.ID+" "+a.ID || got[1] != codex.ID+" "+b.ID {
		t.Fatalf("lapse events %v", got)
	}
	for _, id := range []string{a.ID, b.ID} {
		if s := session(t, d, id); s.EndedAt.String != timefmt.Format(k.t) {
			t.Fatalf("%s ended_at %v", id, s.EndedAt)
		}
	}
	if s := session(t, d, kept.ID); s.EndedAt.Valid {
		t.Fatal("the touched session lapsed")
	}
	// A lapsed session's name is free again.
	if s := startSession(t, c, codex.ID, core.SessionInput{}).Session; s.Name != "codex" {
		t.Fatalf("after the lapse codex's session is %q", s.Name)
	}
	if n, _ := c.ExpireSessions(bg); n != 0 {
		t.Fatalf("second sweep lapsed %d", n)
	}
}

// A claim names the session it was taken in, from the context's origin,
// and loses it with the claim, however the claim ends.
func TestClaimNamesItsSession(t *testing.T) {
	c, d, f := newFixture(t)
	k := newClock(c)
	claude := agent(t, c, f.Owner, "claude")
	codex := agent(t, c, f.Owner, "codex")
	s := startSession(t, c, claude.ID, core.SessionInput{}).Session
	theirs := startSession(t, c, codex.ID, core.SessionInput{}).Session
	in := core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP, Session: s.Name, SessionID: s.ID})

	if _, err := c.Claim(in, claude.ID, f.T1.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := ticket(t, d, f.T1.ID).ClaimSessionID.String; got != s.ID {
		t.Fatalf("claim_session_id %q, want %s", got, s.ID)
	}
	if m := newestMeta(t, c); m["session"] != s.Name || m["session_id"] != s.ID {
		t.Fatalf("meta %v", m)
	}
	if _, err := c.Release(in, claude.ID, f.T1.ID); err != nil {
		t.Fatal(err)
	}
	if got := ticket(t, d, f.T1.ID).ClaimSessionID; got.Valid {
		t.Fatalf("after unclaim: %v", got)
	}

	// Done ends the claim (0006's trigger), and the session goes with it.
	if _, err := c.Claim(in, claude.ID, f.T1.ID, 0); err != nil {
		t.Fatal(err)
	}
	done := f.Statuses[len(f.Statuses)-3] // Done, before Cancelled and Extra
	if status(t, d, done.ID).Category != "done" {
		t.Fatalf("status %s is %s", done.Name, done.Category)
	}
	if _, err := c.MoveTicket(bg, f.Owner.ID, f.T1.ID, done.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if got := ticket(t, d, f.T1.ID); got.ClaimedBy.Valid || got.ClaimSessionID.Valid {
		t.Fatalf("after done: claimed %v session %v", got.ClaimedBy, got.ClaimSessionID)
	}

	// A lapse clears it too.
	if _, err := c.Claim(in, claude.ID, f.T2.ID, time.Minute); err != nil {
		t.Fatal(err)
	}
	k.add(time.Minute)
	if _, err := c.ExpireClaims(bg); err != nil {
		t.Fatal(err)
	}
	if got := ticket(t, d, f.T2.ID); got.ClaimedBy.Valid || got.ClaimSessionID.Valid {
		t.Fatalf("after lapse: claimed %v session %v", got.ClaimedBy, got.ClaimSessionID)
	}

	// An origin naming another agent's session, an unknown one or an ended
	// one records none: the origin is reported, not trusted.
	if err := c.EndSession(bg, claude.ID, s.ID); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"theirs": theirs.ID, "unknown": "no-such-session", "ended": s.ID} {
		ctx := core.WithOrigin(bg, core.Origin{SessionID: id})
		if _, err := c.Claim(ctx, claude.ID, f.O1.ID, 0); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := ticket(t, d, f.O1.ID).ClaimSessionID; got.Valid {
			t.Errorf("%s: claim_session_id %v", name, got)
		}
	}
	// A renewal from another of the claimant's sessions moves the claim to it.
	again := startSession(t, c, claude.ID, core.SessionInput{}).Session
	if _, err := c.Claim(core.WithOrigin(bg, core.Origin{SessionID: again.ID}), claude.ID, f.O1.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := ticket(t, d, f.O1.ID).ClaimSessionID.String; got != again.ID {
		t.Fatalf("renewal: %q, want %s", got, again.ID)
	}
}

// VAQ-233: a touch reports the branch the session is on now, which counts
// as a change; Active marks the session active, and a plain touch doesn't.
func TestTouchBranchAndActive(t *testing.T) {
	c, d, f := newFixture(t)
	k := newClock(c)
	claude := agent(t, c, f.Owner, "claude")
	s := startSession(t, c, claude.ID, core.SessionInput{Branch: "main"}).Session
	if s.ActiveAt != timefmt.Format(start) {
		t.Fatalf("start: active_at %q", s.ActiveAt)
	}
	before := eventCount(t, d)
	touch := func(st core.SessionState) gen.Session {
		t.Helper()
		got, err := c.TouchSession(bg, claude.ID, s.ID, st)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	k.add(30 * time.Second)
	main, feature := "main", "run-z"
	if got := touch(core.SessionState{Branch: &main}); got.ChangedAt != s.ChangedAt || got.ActiveAt != s.ActiveAt || got.Branch != "main" {
		t.Fatalf("same branch: %+v", got)
	}
	k.add(30 * time.Second)
	got := touch(core.SessionState{Branch: &feature})
	if got.Branch != "run-z" || got.ChangedAt != timefmt.Format(k.t) || got.ActiveAt != s.ActiveAt {
		t.Fatalf("new branch: %+v", got)
	}
	if session(t, d, s.ID).Branch != "run-z" {
		t.Fatal("branch not stored")
	}
	k.add(30 * time.Second)
	got = touch(core.SessionState{Active: true})
	if got.ActiveAt != timefmt.Format(k.t) || got.ChangedAt == got.ActiveAt {
		t.Fatalf("active: %+v", got)
	}
	active := got.ActiveAt
	k.add(30 * time.Second)
	if got = touch(core.SessionState{}); got.ActiveAt != active {
		t.Fatalf("plain touch moved active_at: %+v", got)
	}
	// A new doing line is activity too (ruling Z-R8).
	k.add(30 * time.Second)
	doing := "Reading the plan"
	if got = touch(core.SessionState{Doing: &doing}); got.ActiveAt != timefmt.Format(k.t) {
		t.Fatalf("doing: %+v", got)
	}
	if n := eventCount(t, d); n != before {
		t.Fatalf("touches wrote %d events", n-before)
	}
	for _, b := range []string{"a\nb", strings.Repeat("x", core.MaxSessionBranch+1)} {
		var inv *core.Invalid
		if _, err := c.TouchSession(bg, claude.ID, s.ID, core.SessionState{Branch: &b}); !errors.As(err, &inv) {
			t.Errorf("%q: %v", b, err)
		}
	}
}

// VAQ-233: waiting_since is when the current wait began: set when waiting
// turns non-empty or changes kind, kept while it stays, cleared with it.
func TestWaitingSince(t *testing.T) {
	c, _, f := newFixture(t)
	k := newClock(c)
	claude := agent(t, c, f.Owner, "claude")
	s := startSession(t, c, claude.ID, core.SessionInput{}).Session
	if s.WaitingSince != "" {
		t.Fatalf("start: %q", s.WaitingSince)
	}
	touch := func(w string) gen.Session {
		t.Helper()
		got, err := c.TouchSession(bg, claude.ID, s.ID, core.SessionState{Waiting: &w})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	k.add(time.Second)
	in := timefmt.Format(k.t)
	if got := touch(core.WaitingInput); got.WaitingSince != in {
		t.Fatalf("input: %q", got.WaitingSince)
	}
	k.add(time.Second)
	if got := touch(core.WaitingInput); got.WaitingSince != in {
		t.Fatalf("input again: %q", got.WaitingSince)
	}
	k.add(time.Second)
	if got := touch(core.WaitingPermission); got.WaitingSince != timefmt.Format(k.t) {
		t.Fatalf("permission: %q", got.WaitingSince)
	}
	k.add(time.Second)
	if got := touch(""); got.WaitingSince != "" {
		t.Fatalf("cleared: %q", got.WaitingSince)
	}
}

// VAQ-233, ruling Z-R8: an event caused in a session marks the session
// active in the event's own transaction, and its meta names the session by
// id as well as by name; another actor's session is never marked.
func TestEventMarksSessionActive(t *testing.T) {
	c, d, f := newFixture(t)
	k := newClock(c)
	claude := agent(t, c, f.Owner, "claude")
	codex := agent(t, c, f.Owner, "codex")
	s := startSession(t, c, claude.ID, core.SessionInput{}).Session
	theirs := startSession(t, c, codex.ID, core.SessionInput{}).Session
	k.add(time.Minute)
	in := core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP, Session: s.Name, SessionID: s.ID})
	before := eventCount(t, d)
	if _, err := c.AddComment(in, claude.ID, f.T1.ID, "On it."); err != nil {
		t.Fatal(err)
	}
	if n := eventCount(t, d); n != before+1 {
		t.Fatalf("%d events", n-before)
	}
	if got := session(t, d, s.ID); got.ActiveAt != timefmt.Format(k.t) || got.ChangedAt != s.ChangedAt {
		t.Fatalf("session %+v", got)
	}
	if m := newestMeta(t, c); m["session_id"] != s.ID || m["session"] != s.Name {
		t.Fatalf("meta %v", m)
	}
	k.add(time.Minute)
	other := core.WithOrigin(bg, core.Origin{SessionID: theirs.ID})
	if _, err := c.AddComment(other, claude.ID, f.T1.ID, "Again."); err != nil {
		t.Fatal(err)
	}
	if got := session(t, d, theirs.ID); got.ActiveAt != theirs.ActiveAt {
		t.Fatalf("another actor's session marked: %+v", got)
	}
}
