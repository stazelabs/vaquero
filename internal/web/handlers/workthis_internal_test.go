package handlers

import (
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/readiness"
	"github.com/stazelabs/vaquero/internal/timefmt"
	"github.com/stazelabs/vaquero/internal/web/templates"
)

// TestWorkThisSteps holds Work this's rule (VAQ-232): the step comes from
// the ticket's readiness and claim, with the needs-a-plan queue's own
// predicate for Plan it, and the work prompt for Work it and Continue it
// (V-R19), an epic's Work it from the board's epic_ready.
func TestWorkThisSteps(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	later := timefmt.Format(now.Add(10 * time.Minute))
	earlier := timefmt.Format(now.Add(-time.Minute))
	rd := func(reason, action, epic string) *readiness.Readiness {
		return &readiness.Readiness{Reasons: []string{reason}, Action: action, Epic: epic}
	}
	todo := ticketFacts{Key: "VAQ-2", Category: "todo", Workflow: true, Plannable: true}
	// shut is a ticket whose plan target the queue leaves out: ListPlanTargets
	// decides which (TestTicketPageWorkThisPlansOnlyTheQueue holds each).
	shut := todo
	shut.Plannable = false
	epicChanged := rd(readiness.EpicChanged("VAQ-1's description"), readiness.ActionAskAgain, "VAQ-1")
	ready := ticketFacts{Key: "VAQ-2", Category: "todo", Workflow: true, Ready: true}
	epic := ticketFacts{Key: "VAQ-2", Category: "todo", Workflow: true, EpicReady: true}
	// blockedEpic is an epic whose sub-ticket is blocked from outside it:
	// the board's epic_ready is false (TestTicketPageWorkThisEpic holds it).
	blockedEpic := ticketFacts{Key: "VAQ-2", Category: "todo", Workflow: true}
	off := ticketFacts{Key: "VAQ-2", Category: "todo"}
	building := ticketFacts{Key: "VAQ-2", Category: "in_progress", Workflow: true}
	lapsed := building
	lapsed.ClaimantID, lapsed.Claimant, lapsed.ClaimExpires = "a1", "claude", earlier
	claimed := building
	claimed.ClaimantID, claimed.Claimant, claimed.ClaimExpires = "a1", "claude", later
	session := board.NowSession{Name: "claude-2", Claims: []string{"VAQ-2"}, ProjectKeys: []string{"VAQ"}}
	other := board.NowSession{Name: "codex", Claims: []string{"VAQ-9"}, ProjectKeys: []string{"VAQ"}}

	cases := []struct {
		name     string
		t        ticketFacts
		rd       *readiness.Readiness
		sessions []board.NowSession
		step     templates.WorkStep
		prompt   string
		command  string
	}{
		{"no plan", todo, rd(readiness.AskForApproval, readiness.ActionAsk, ""), nil,
			templates.WorkPlan, "/mcp__vaquero__plan VAQ-2", "vaquero workflow plan --ticket VAQ-2"},
		{"stale approval", todo, rd(readiness.Changed("its description"), readiness.ActionAskAgain, ""), nil,
			templates.WorkPlan, "/mcp__vaquero__plan VAQ-2", "vaquero workflow plan --ticket VAQ-2"},
		{"epic changed", todo, rd(readiness.EpicChanged("VAQ-1's description"), readiness.ActionAskAgain, "VAQ-1"), nil,
			templates.WorkPlan, "/mcp__vaquero__plan VAQ-1", "vaquero workflow plan --ticket VAQ-1"},
		{"target has an open plan approval", shut, rd(readiness.AskForApproval, readiness.ActionAsk, ""), nil, "", "", ""},
		{"target has an open question", shut, rd(readiness.AskForApproval, readiness.ActionAsk, ""), nil, "", "", ""},
		{"target assigned", shut, rd(readiness.Changed("its description"), readiness.ActionAskAgain, ""), nil, "", "", ""},
		{"target claimed", shut, epicChanged, nil, "", "", ""},
		{"epic target done", shut, epicChanged, nil, "", "", ""},
		{"epic target cancelled", shut, epicChanged, nil, "", "", ""},
		{"files unchecked", todo, rd(readiness.Unchecked(readiness.WhyNoGit), "", ""), nil, "", "", ""},
		{"held on Go", todo, rd(readiness.OnHold, readiness.ActionGo, ""), nil, "", "", ""},
		{"backlog", ticketFacts{Key: "VAQ-2", Category: "backlog", Workflow: true}, nil, nil, "", "", ""},
		{"ready", ready, &readiness.Readiness{Ready: true, Reasons: []string{}}, []board.NowSession{other},
			templates.WorkWork, "/mcp__vaquero__work VAQ-2", "vaquero workflow work --ticket VAQ-2"},
		{"in progress, claim lapsed", lapsed, nil, nil,
			templates.WorkContinue, "/mcp__vaquero__work VAQ-2", "vaquero workflow work --ticket VAQ-2"},
		{"in progress, no claim", building, nil, nil,
			templates.WorkContinue, "/mcp__vaquero__work VAQ-2", "vaquero workflow work --ticket VAQ-2"},
		{"ready epic", epic, &readiness.Readiness{Ready: true, Reasons: []string{}}, nil,
			templates.WorkWork, "/mcp__vaquero__work VAQ-2", "vaquero workflow work --ticket VAQ-2"},
		{"epic with a sub-ticket blocked from outside", blockedEpic, &readiness.Readiness{Ready: true, Reasons: []string{}}, nil, "", "", ""},
		{"workflow off, unblocked epic", ticketFacts{Key: "VAQ-2", Category: "todo", EpicReady: true}, nil, nil,
			templates.WorkWork, "/mcp__vaquero__work VAQ-2", "vaquero workflow work --ticket VAQ-2"},
		{"done", ticketFacts{Key: "VAQ-2", Category: "done", Workflow: true}, nil, nil, "", "", ""},
		{"workflow off, ready", ticketFacts{Key: "VAQ-2", Category: "todo", Ready: true}, nil, nil,
			templates.WorkWork, "/mcp__vaquero__work VAQ-2", "vaquero workflow work --ticket VAQ-2"},
		{"workflow off, no plan", ticketFacts{Key: "VAQ-2", Category: "todo", Ready: true},
			rd(readiness.AskForApproval, readiness.ActionAsk, ""), nil,
			templates.WorkWork, "/mcp__vaquero__work VAQ-2", "vaquero workflow work --ticket VAQ-2"},
		{"workflow off, not ready", off, nil, nil, "", "", ""},
	}
	for _, c := range cases {
		got := workThis(c.t, c.rd, c.sessions, now)
		if got.Step != c.step || got.Prompt != c.prompt || got.Command != c.command || got.Held != nil || got.ClaimNote != "" {
			t.Errorf("%s: got %+v, want step %q, prompt %q, command %q", c.name, got, c.step, c.prompt, c.command)
		}
	}

	// A live claim whose session ended: the claim note, no line.
	got := workThis(claimed, nil, []board.NowSession{other}, now)
	if got.Step != "" || got.Prompt != "" || got.Held != nil || got.ClaimNote != "Claimed by claude until 12:10 UTC" {
		t.Errorf("claimed with no live session: %+v", got)
	}
	// A live session claiming it holds it.
	got = workThis(claimed, nil, []board.NowSession{other, session}, now)
	if got.Held == nil || got.Held.Name != "claude-2" || got.Step != "" || got.Prompt != "" || got.ClaimNote != "" {
		t.Errorf("held by a session: %+v", got)
	}
	// So does a live session waiting on a decision naming it.
	waits := board.NowSession{Name: "dec", State: board.NowDecision, Ticket: &board.NowTicket{Key: "VAQ-2"}, ProjectKeys: []string{"VAQ"}}
	got = workThis(todo, rd(readiness.AskForApproval, readiness.ActionAsk, ""), []board.NowSession{waits}, now)
	if got.Held == nil || got.Held.Name != "dec" || got.Step != "" {
		t.Errorf("waited on: %+v", got)
	}
}
