package core_test

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/core"
	"github.com/stazelabs/vaquero/internal/db/dbtest"
	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// holdFixture is the fixture with VAQ's workflow on and T1 and T2 in
// Backlog, and the clock an hour on, so a move's stamp is new.
func holdFixture(t *testing.T) (*core.Core, dbtest.DB, fixture) {
	t.Helper()
	c, d, f := newFixture(t)
	if _, err := c.UpdateProject(bg, f.Owner.ID, f.Project.ID, core.ProjectPatch{Workflow: new(true)}); err != nil {
		t.Fatal(err)
	}
	for _, tk := range []*gen.Ticket{&f.T1, &f.T2} {
		moved, err := c.MoveTicket(bg, f.Owner.ID, tk.ID, backlogOf(f).ID, "", "")
		if err != nil {
			t.Fatal(err)
		}
		*tk = moved
	}
	c.Now = func() time.Time { return start.Add(time.Hour) }
	return c, d, f
}

func backlogOf(f fixture) gen.Status { return f.Statuses[0] }
func todoOf(f fixture) gen.Status    { return f.Statuses[1] }

func ticketRow(t *testing.T, c *core.Core, id string) gen.Ticket {
	t.Helper()
	tk, err := gen.New(c.DB).GetTicket(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// askOn asks a question naming tickets, as an agent.
func askOn(t *testing.T, c *core.Core, f fixture, ids ...string) gen.Decision {
	t.Helper()
	in := question(f)
	in.TicketIDs = ids
	q, err := c.AskDecision(bg, builder(t, c, f).ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func movedOf(t *testing.T, p map[string]any) []map[string]any {
	t.Helper()
	raw, _ := p["moved"].([]any)
	out := make([]map[string]any, len(raw))
	for i, m := range raw {
		out[i], _ = m.(map[string]any)
	}
	return out
}

func TestAnswerMovesOn(t *testing.T) {
	c, d, f := holdFixture(t)
	if backlogOf(f).Category != "backlog" || todoOf(f).Category != "todo" || todoOf(f).Name != "Todo" {
		t.Fatalf("statuses %+v", f.Statuses)
	}
	q := askOn(t, c, f, f.T1.ID)
	before := eventCount(t, d)
	ans, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age"})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Held != 0 || decisionRow(t, c, q.ID).Held != 0 {
		t.Fatalf("held %+v", ans)
	}
	tk := ticketRow(t, c, f.T1.ID)
	now := timefmt.Format(c.Now())
	if tk.StatusID != todoOf(f).ID || tk.Version != f.T1.Version+1 || tk.StatusChangedAt != now || tk.UpdatedAt != now {
		t.Fatalf("ticket %+v", tk)
	}
	// The end of its column: past the ticket already in Todo.
	if max, _ := gen.New(c.DB).MaxPositionInStatus(bg, todoOf(f).ID); tk.Position != max {
		t.Fatalf("position %v, column end %v", tk.Position, max)
	}
	if n := eventCount(t, d); n != before+1 {
		t.Fatalf("%d events, want 1", n-before)
	}
	kind, p := lastEvent(t, d)
	if kind != core.EvDecisionAnswered || p["held"] != false {
		t.Fatalf("%s %v", kind, p)
	}
	m := movedOf(t, p)
	if len(m) != 1 || m[0]["ticket_id"] != f.T1.ID || m[0]["from_status"] != "Backlog" || m[0]["to_status"] != "Todo" {
		t.Fatalf("moved %v", p["moved"])
	}
	evs, err := d.RQ.ListTicketEvents(bg, sql.NullString{String: f.T1.ID, Valid: true})
	if err != nil || len(evs) == 0 || evs[0].Kind != core.EvDecisionAnswered {
		t.Fatalf("history %v %v", err, evs)
	}
}

// A question naming two tickets moves both in its one project event, and
// each ticket's history shows it.
func TestAnswerMovesOnSeveral(t *testing.T) {
	c, d, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID, f.T2.ID)
	before := eventCount(t, d)
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age"}); err != nil {
		t.Fatal(err)
	}
	if n := eventCount(t, d); n != before+1 {
		t.Fatalf("%d events, want 1", n-before)
	}
	_, p := lastEvent(t, d)
	if m := movedOf(t, p); len(m) != 2 {
		t.Fatalf("moved %v", p["moved"])
	}
	for _, id := range []string{f.T1.ID, f.T2.ID} {
		if ticketRow(t, c, id).StatusID != todoOf(f).ID {
			t.Fatalf("%s not moved", id)
		}
		evs, _ := d.RQ.ListTicketEvents(bg, sql.NullString{String: id, Valid: true})
		if len(evs) == 0 || evs[0].Kind != core.EvDecisionAnswered {
			t.Fatalf("history of %s: %v", id, evs)
		}
	}
}

// Another open question naming the ticket keeps it where it is.
func TestAnswerWithAnotherOpenQuestion(t *testing.T) {
	c, _, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID)
	askOn(t, c, f, f.T1.ID)
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age"}); err != nil {
		t.Fatal(err)
	}
	if ticketRow(t, c, f.T1.ID).StatusID != backlogOf(f).ID {
		t.Fatal("moved with a question still open")
	}
}

func TestAnswerHolds(t *testing.T) {
	c, d, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID)
	before := eventCount(t, d)
	ans, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Held != 1 || ans.State != "answered" || decisionRow(t, c, q.ID).Held != 1 {
		t.Fatalf("%+v", ans)
	}
	if tk := ticketRow(t, c, f.T1.ID); tk.StatusID != backlogOf(f).ID || tk.Version != f.T1.Version {
		t.Fatalf("held but moved: %+v", tk)
	}
	if n := eventCount(t, d); n != before+1 {
		t.Fatalf("%d events, want 1", n-before)
	}
	kind, p := lastEvent(t, d)
	if kind != core.EvDecisionAnswered || p["held"] != true || len(movedOf(t, p)) != 0 {
		t.Fatalf("%s %v", kind, p)
	}

	// A plan approval holds too, and still records its approval rows.
	ap, err := c.AskDecision(bg, builder(t, c, f).ID, core.DecisionInput{ProjectID: f.Project.ID, TicketIDs: []string{f.T2.ID}, Kind: core.DecisionApproval, Subject: "plan", Question: "Plan?"})
	if err != nil {
		t.Fatal(err)
	}
	if ans, err := c.AnswerDecision(bg, f.Owner.ID, ap.ID, core.Answer{Option: "Approve", Hold: true}); err != nil || ans.Held != 1 {
		t.Fatalf("%v %+v", err, ans)
	}
	if _, p := lastEvent(t, d); p["approved"] != true || p["held"] != true {
		t.Fatalf("%v", p)
	}
}

func TestHoldRefusedWhereNoStepApplies(t *testing.T) {
	const msg = "Only an answer that moves something on can be held."
	c, d, f := holdFixture(t)
	// A ticket already in Todo.
	if _, err := c.MoveTicket(bg, f.Owner.ID, f.T1.ID, todoOf(f).ID, "", ""); err != nil {
		t.Fatal(err)
	}
	q := askOn(t, c, f, f.T1.ID)
	// An approval answered otherwise than Approve.
	run := runFor(t, c, f, "run-h")
	ap, err := c.AskDecision(bg, builder(t, c, f).ID, core.DecisionInput{ProjectID: f.Project.ID, RunID: run.Name, Kind: core.DecisionApproval, Subject: "merge", Question: "Merge?"})
	if err != nil {
		t.Fatal(err)
	}
	before := eventCount(t, d)
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true}); invalidMsg(err) != msg {
		t.Fatalf("todo ticket: %v", err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, ap.ID, core.Answer{Option: "Request changes", Hold: true}); invalidMsg(err) != msg {
		t.Fatalf("request changes: %v", err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, ap.ID, core.Answer{Text: "Approve it later", Hold: true}); invalidMsg(err) != msg {
		t.Fatalf("free text: %v", err)
	}
	// The workflow off: never a hold.
	if _, err := c.UpdateProject(bg, f.Owner.ID, f.Project.ID, core.ProjectPatch{Workflow: new(false)}); err != nil {
		t.Fatal(err)
	}
	q2 := askOn(t, c, f, f.T2.ID)
	before++ // the switch's event
	before++ // the question's
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q2.ID, core.Answer{Option: "By age", Hold: true}); invalidMsg(err) != msg {
		t.Fatalf("workflow off: %v", err)
	}
	if n := eventCount(t, d); n != before {
		t.Fatalf("refusals wrote %d events", n-before)
	}
	if decisionRow(t, c, q.ID).State != "open" || decisionRow(t, c, ap.ID).State != "open" || decisionRow(t, c, q2.ID).State != "open" {
		t.Fatal("a refused hold answered")
	}
	// With the workflow off an answer behaves as before: nothing moves.
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q2.ID, core.Answer{Option: "By age"}); err != nil {
		t.Fatal(err)
	}
	if ticketRow(t, c, f.T2.ID).StatusID != backlogOf(f).ID {
		t.Fatal("workflow off moved a ticket")
	}
	if _, p := lastEvent(t, d); p["moved"] != nil {
		t.Fatalf("%v", p)
	}
}

func TestGoDecision(t *testing.T) {
	const notHeld = "That isn't on hold."
	c, d, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID)
	if _, err := c.GoDecision(bg, f.Owner.ID, q.ID, core.Answer{}); invalidMsg(err) != notHeld {
		t.Fatalf("open: %v", err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true}); err != nil {
		t.Fatal(err)
	}
	// The answer's refusals: an agent as itself, MCP unrelayed, a relay
	// without the owner's words.
	a := builder(t, c, f)
	if _, err := c.GoDecision(bg, a.ID, q.ID, core.Answer{}); invalidMsg(err) != "Only the owner answers a decision; relay the owner's answer with their words." {
		t.Fatalf("agent: %v", err)
	}
	mcp := core.WithOrigin(bg, core.Origin{Surface: core.SurfaceMCP})
	if _, err := c.GoDecision(mcp, f.Owner.ID, q.ID, core.Answer{}); invalidMsg(err) != "Run vaquero mcp with --agent NAME to relay the owner's answer." {
		t.Fatalf("mcp: %v", err)
	}
	if _, err := c.GoDecision(mcp, f.Owner.ID, q.ID, core.Answer{RelayedBy: a.ID}); invalidMsg(err) != "Quote the owner's answer when relaying it." {
		t.Fatalf("no words: %v", err)
	}
	if decisionRow(t, c, q.ID).Held != 1 {
		t.Fatal("a refused Go resumed")
	}
	before := eventCount(t, d)
	got, err := c.GoDecision(mcp, f.Owner.ID, q.ID, core.Answer{RelayedBy: a.ID, Words: "Go ahead."})
	if err != nil {
		t.Fatal(err)
	}
	if got.Held != 0 || decisionRow(t, c, q.ID).Held != 0 || got.State != "answered" {
		t.Fatalf("%+v", got)
	}
	if ticketRow(t, c, f.T1.ID).StatusID != todoOf(f).ID {
		t.Fatal("Go didn't move the ticket")
	}
	if n := eventCount(t, d); n != before+1 {
		t.Fatalf("%d events, want 1", n-before)
	}
	kind, p := lastEvent(t, d)
	if kind != core.EvDecisionResumed || p["decision_id"] != q.ID || p["kind"] != "question" || p["relayed_by"] != "builder" {
		t.Fatalf("%s %v", kind, p)
	}
	if m := movedOf(t, p); len(m) != 1 || m[0]["ticket_id"] != f.T1.ID || m[0]["to_status"] != "Todo" {
		t.Fatalf("moved %v", p["moved"])
	}
	// Go twice, or on an answer that wasn't held.
	if _, err := c.GoDecision(bg, f.Owner.ID, q.ID, core.Answer{}); invalidMsg(err) != notHeld {
		t.Fatalf("again: %v", err)
	}
	q2 := askOn(t, c, f, f.T2.ID)
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q2.ID, core.Answer{Option: "By age"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GoDecision(bg, f.Owner.ID, q2.ID, core.Answer{}); invalidMsg(err) != notHeld {
		t.Fatalf("unheld: %v", err)
	}
	if _, err := c.GoDecision(bg, f.Owner.ID, "nope", core.Answer{}); err == nil {
		t.Fatal("a missing decision went")
	}
}

func TestGoInArchivedProject(t *testing.T) {
	c, _, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID)
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetProjectArchived(bg, f.Owner.ID, f.Project.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GoDecision(bg, f.Owner.ID, q.ID, core.Answer{}); invalidMsg(err) != "Restore this project to record decisions in it." {
		t.Fatalf("%v", err)
	}
}

// Go on a held approval moves nothing and clears the hold.
func TestGoOnApproval(t *testing.T) {
	c, d, f := holdFixture(t)
	run, err := c.CreateRun(bg, f.Owner.ID, f.Project.ID, core.RunInput{Name: "run-r"})
	if err != nil {
		t.Fatal(err)
	}
	merge(t, c, run.ID)
	ap, err := c.AskDecision(bg, builder(t, c, f).ID, core.DecisionInput{ProjectID: f.Project.ID, TicketIDs: []string{f.T1.ID}, Kind: core.DecisionApproval, Subject: "release", Question: "Release?", Tag: "v1.0.0", Runs: []string{"run-r"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, ap.ID, core.Answer{Option: "Approve", Hold: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GoDecision(bg, f.Owner.ID, ap.ID, core.Answer{}); err != nil {
		t.Fatal(err)
	}
	kind, p := lastEvent(t, d)
	if kind != core.EvDecisionResumed || len(movedOf(t, p)) != 0 || decisionRow(t, c, ap.ID).Held != 0 {
		t.Fatalf("%s %v", kind, p)
	}
	if ticketRow(t, c, f.T1.ID).StatusID != backlogOf(f).ID {
		t.Fatal("an approval's Go moved a ticket")
	}
}

// Review Focus 2, ruling 5: Go takes the step as things are now; a ticket
// the owner moved out of the backlog meanwhile is left alone.
func TestGoMovesOnlyBacklogTickets(t *testing.T) {
	c, d, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID, f.T2.ID)
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true}); err != nil {
		t.Fatal(err)
	}
	inProgress := f.Statuses[2]
	if inProgress.Category != "in_progress" {
		t.Fatalf("%+v", inProgress)
	}
	if _, err := c.MoveTicket(bg, f.Owner.ID, f.T2.ID, inProgress.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	t2 := ticketRow(t, c, f.T2.ID)
	if _, err := c.GoDecision(bg, f.Owner.ID, q.ID, core.Answer{}); err != nil {
		t.Fatal(err)
	}
	if ticketRow(t, c, f.T1.ID).StatusID != todoOf(f).ID {
		t.Fatal("T1 not moved")
	}
	if got := ticketRow(t, c, f.T2.ID); got.StatusID != inProgress.ID || got.Version != t2.Version {
		t.Fatalf("T2 moved: %+v", got)
	}
	_, p := lastEvent(t, d)
	if m := movedOf(t, p); len(m) != 1 || m[0]["ticket_id"] != f.T1.ID {
		t.Fatalf("moved %v", p["moved"])
	}
}

// A decision's step stays in its project: a ticket moved to another
// project since the question was asked is never moved by it.
func TestStepStaysInItsProject(t *testing.T) {
	c, d, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID, f.T2.ID)
	held := askOn(t, c, f, f.T2.ID)
	moved, err := c.MoveTicketToProject(bg, f.Owner.ID, f.T1.ID, f.Other.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := gen.New(c.DB).GetStatus(bg, moved.StatusID); st.Category != "backlog" {
		t.Fatalf("moved into %+v", st)
	}
	// T2 is named by another open question, so nothing qualifies: the
	// moved ticket doesn't count.
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true}); invalidMsg(err) != "Only an answer that moves something on can be held." {
		t.Fatalf("held on a ticket in another project: %v", err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age"}); err != nil {
		t.Fatal(err)
	}
	if got := ticketRow(t, c, f.T1.ID); got.StatusID != moved.StatusID || got.Version != moved.Version {
		t.Fatalf("the moved ticket moved: %+v", got)
	}
	if _, p := lastEvent(t, d); len(movedOf(t, p)) != 0 {
		t.Fatalf("moved %v", p["moved"])
	}
	// A held answer whose ticket moves away: Go moves nothing.
	if _, err := c.AnswerDecision(bg, f.Owner.ID, held.ID, core.Answer{Option: "By age", Hold: true}); err != nil {
		t.Fatal(err)
	}
	moved2, err := c.MoveTicketToProject(bg, f.Owner.ID, f.T2.ID, f.Other.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.GoDecision(bg, f.Owner.ID, held.ID, core.Answer{}); err != nil {
		t.Fatal(err)
	}
	if got := ticketRow(t, c, f.T2.ID); got.StatusID != moved2.StatusID || got.Version != moved2.Version {
		t.Fatalf("Go moved a ticket in another project: %+v", got)
	}
	if kind, p := lastEvent(t, d); kind != core.EvDecisionResumed || len(movedOf(t, p)) != 0 {
		t.Fatalf("%s %v", kind, p)
	}
}

// Another project's open question doesn't hold a ticket back.
func TestOtherOpenCountsOnlyItsProject(t *testing.T) {
	c, d, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID)
	// An open question in OTH naming T1, written directly (core refuses
	// a ticket outside the decision's project).
	if _, err := c.DB.Exec(`INSERT INTO decisions (id, project_id, kind, question, options, asked_by, asked_at)
		VALUES ('01OTHQ', ?, 'question', 'Elsewhere?', '[]', ?, '2026-11-18T12:00:00Z')`, f.Other.ID, f.Owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DB.Exec(`INSERT INTO decision_tickets (decision_id, ticket_id) VALUES ('01OTHQ', ?)`, f.T1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age"}); err != nil {
		t.Fatal(err)
	}
	if ticketRow(t, c, f.T1.ID).StatusID != todoOf(f).ID {
		t.Fatal("another project's question held the ticket back")
	}
	if _, p := lastEvent(t, d); len(movedOf(t, p)) != 1 {
		t.Fatalf("moved %v", p["moved"])
	}
}

// Ruling 9: a relayed Go quotes the owner's instruction; a direct Go has
// no words.
func TestRelayedGoKeepsItsWords(t *testing.T) {
	c, d, f := holdFixture(t)
	a := builder(t, c, f)
	for _, tc := range []struct {
		ticket string
		go_    core.Answer
		want   any
	}{
		{f.T1.ID, core.Answer{RelayedBy: a.ID, Words: "  Go ahead with it.  "}, "Go ahead with it."},
		{f.T2.ID, core.Answer{}, nil},
	} {
		q := askOn(t, c, f, tc.ticket)
		if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.GoDecision(bg, f.Owner.ID, q.ID, tc.go_); err != nil {
			t.Fatal(err)
		}
		if _, p := lastEvent(t, d); p["words"] != tc.want {
			t.Fatalf("words %v, want %v", p["words"], tc.want)
		}
	}
	// Cut like the other payload text.
	q := askOn(t, c, f, f.T1.ID)
	if _, err := c.MoveTicket(bg, f.Owner.ID, f.T1.ID, backlogOf(f).ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GoDecision(bg, f.Owner.ID, q.ID, core.Answer{RelayedBy: a.ID, Words: strings.Repeat("go ", 200)}); err != nil {
		t.Fatal(err)
	}
	if _, p := lastEvent(t, d); len([]rune(p["words"].(string))) > 200 {
		t.Fatalf("words not cut: %d", len(p["words"].(string)))
	}
}

// VAQ-243: a hold made before the workflow was switched off still goes.
// Go clears held, moves nothing (workflow off has no step) and writes
// exactly one decision.resumed.
func TestGoAfterWorkflowOff(t *testing.T) {
	c, d, f := holdFixture(t)
	q := askOn(t, c, f, f.T1.ID)
	if _, err := c.AnswerDecision(bg, f.Owner.ID, q.ID, core.Answer{Option: "By age", Hold: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateProject(bg, f.Owner.ID, f.Project.ID, core.ProjectPatch{Workflow: new(false)}); err != nil {
		t.Fatal(err)
	}
	before := eventCount(t, d)
	got, err := c.GoDecision(bg, f.Owner.ID, q.ID, core.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Held != 0 || decisionRow(t, c, q.ID).Held != 0 {
		t.Fatalf("still held: %+v", got)
	}
	if ticketRow(t, c, f.T1.ID).StatusID != backlogOf(f).ID {
		t.Fatal("Go moved a ticket with the workflow off")
	}
	if n := eventCount(t, d); n != before+1 {
		t.Fatalf("%d events, want 1", n-before)
	}
	kind, p := lastEvent(t, d)
	if kind != core.EvDecisionResumed || p["decision_id"] != q.ID {
		t.Fatalf("%s %v", kind, p)
	}
	if _, ok := p["moved"]; ok {
		t.Fatalf("moved %v, want none", p["moved"])
	}
}
