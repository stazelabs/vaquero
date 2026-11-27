# Move on or hold (VAQ-222) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** answering a ticket's last open question, or a plan, merge or release approval, offers "{option}, move on" or "{option}, hold"; Go releases a hold later; agents find planning work through `ready`.

**Architecture:** One migration (`0016_hold.sql`, `decisions.held`). Core owns the rule in one pure function (`core.StepFor`), fed by one batch query, and used by `AnswerDecision`, the new `GoDecision`, and the cards. Readiness gains a fifth reason. `ready` gains `work=plan`. The surfaces carry the pair and the Go button.

**Tech Stack:** Go 1.27, sqlc (modernc SQLite) and goose, templ, htmx 2, app.js, chromedp e2e.

**Spec:** `docs/superpowers/specs/2026-11-27-move-on-or-hold-design.md`, with its ten rulings and the planning amendment (`Answer.Hold`). Branch `run-v` from main after run U merges (run U lands first: VAQ-196's `withdraw_decision`, VAQ-219's card fix).

## Global Constraints

- The gate is `make gen && make fmt && make vet && make lint && VQ_GIT_REQUIRE=1 make test`. A page, template, CSS or app.js change adds `VQ_E2E_REQUIRE_CHROME=1 make e2e`. `make ci` runs at the end.
- Only `internal/core` writes the tracker, and each operation writes exactly one event. `TestEveryOperationEmitsOneEventOrNothing` must cover `GoDecision`, and an answer that moves tickets still writes one `decision.answered` event.
- Only the owner answers and resumes. A relay needs `--agent` and the owner's words; through MCP it is always relayed. An archived project refuses both.
- Workflow off behaves exactly as before: no pair, no hold, no On hold entries, `ready` unchanged. `TestWorkflowOffUnchanged`'s goldens stay unchanged.
- The migration is additive. Released fixtures in `testdata/upgrade` are never touched; `coreseed` gains a held question and a held approval.
- Copy: sentence case, buttons name the action ("One colour, move to Todo", "Approve, build it", "Approve, merge", "Approve, release", "{option}, hold", "Go: move to Todo", "Go: build it"). The toast for a hold is "Answered and held. Press Go when it should go ahead." A Go refusal reads "That isn't on hold." A Hold where no pair applies reads "Only an answer that moves something on can be held."
- Never point a dev build, a test or a server at port 7878 or the owner's data directory. Commit only named paths. Trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Subagents never edit CLAUDE.md or `.claude/`; each report ends with "Proposed CLAUDE.md wording".

## Review Focus

1. **An approval answered from an older client.** An API, CLI or MCP call without `move_on`/`--move-on`/`--hold`, or a web card drawn before the upgrade, must hold a plan, merge or release approval (workflow on), and must never hold a question that moves nothing. Tests in Tasks 4 and 5.
2. **A ticket the owner moved while held.** Go on a held question moves only tickets still in the backlog group; a ticket already in Todo or later is left exactly as it is, and the event's `moved` lists none for it (Task 1 `TestGoMovesOnlyBacklogTickets`).
3. **Several tickets on one question.** A question naming VAQ-1 (backlog, no other open question) and VAQ-2 (backlog, another open question) moves only VAQ-1 and still labels the button "move to Todo" (Task 1 `TestStepForSeveralTickets`).
4. **Held and stale together.** A held plan approval whose plan then changed reads "Changed since approval: the plan. Ask again.", not on hold (Task 2 `TestHeldButStale`).
5. **Held answers don't double-list.** A held answer shows in On hold, not in Answered today, and drops out of On hold after Go (Task 5).

---

### Task 1: Schema, the step rule, and core

**Files:**
- Create: `internal/db/migrations/0016_hold.sql`. Add `held INTEGER NOT NULL DEFAULT 0 CHECK (held IN (0, 1))` to `decisions`.
- Modify: `internal/db/queries/decisions.sql`:
  - `CreateDecision` lists `held` last, so `gen.CreateDecisionParams(d)` still converts.
  - `AnswerDecision` sets `held = ?`.
  - Add `ResumeDecision :exec` (`held = 0`).
  - Add `ListStepTickets :many`: by `sqlc.slice('ids')` of decision ids, each row is `decision_id`, `ticket_id`, the ticket's `status_category`, and `other_open`, the number of open questions other than this decision that name the ticket.
  - `ListAnsweredSince` leaves out `held = 1`.
  - Add `ListHeldDecisions :many` (non-archived projects, `state = 'answered' AND held = 1`, oldest answer first).
- Modify: `internal/db/queries/readiness.sql`. `ListPlanApprovalAnswers` selects `d.held`.
- Create: `internal/core/steps.go`.
- Modify: `internal/core/decisions.go`:
  - `Answer` gains `Hold bool`.
  - `DecisionPayload` gains `Held bool` (no omitempty) and `Moved []MovedTicket`.
  - `AnswerDecision` gains the step.
  - Add `GoDecision`.
- Modify: `internal/core/events.go` (`EvDecisionResumed = "decision.resumed"` in `EventKinds()`), `internal/web/templates/activity.go` (wording "resumed", "and moved VAQ-N to Todo"), `internal/core/coreseed/seed.go` (a held question and a held approval). The seed's existing approval answer stays as it is, moving on.
- Test: `internal/core/steps_test.go`, `internal/core/decisions_hold_test.go`, `internal/core/events_test.go` (one event), `internal/db/upgrade_test.go` (passes unchanged).

**Interfaces (produced):**

```go
type StepTicket struct{ ID, Category string; OtherOpen int64 }
type MovedTicket struct {
	TicketID   string `json:"ticket_id"`
	FromStatus string `json:"from_status"`
	ToStatus   string `json:"to_status"`
}
type Step struct {
	Applies bool
	Label   string   // "move to Todo", "build it", "merge", "release"
	Move    []string // ticket ids a question moves to Todo
}
// StepFor is the pair's rule (design "When the pair applies"); option is the answer chosen,
// or "" to ask whether any option has a step.
func StepFor(d gen.Decision, workflowOn bool, option string, tickets []StepTicket) Step
func (c *Core) GoDecision(ctx context.Context, owner, decisionID string, a Answer) (gen.Decision, error) // a.RelayedBy and a.Words only
```

- [ ] **Step 1: Failing tests.**
  - `TestStepForQuestion`, workflow on. Applies when the ticket is backlog with `OtherOpen` 0, giving `Label` "move to Todo" and `Move` [id]. Doesn't apply for a todo ticket, with `OtherOpen` 1, for a ruling, or with the workflow off.
  - `TestStepForSeveralTickets`: Review Focus 3.
  - `TestStepForApprovals`: plan Approve gives "build it", merge Approve "merge", release Approve "release", with `Move` empty. "Request changes" doesn't apply.
  - `TestAnswerMovesOn`: answering the last question moves the ticket to the first todo status at the end of its column, version raised and `status_changed_at` set. It writes exactly one `decision.answered` event, with `held:false` and `moved` naming from and to. The ticket's history shows it.
  - `TestAnswerHolds`: `Hold: true` writes `held = 1` and `held:true` and moves nothing. `Hold: true` where no step applies is refused with "Only an answer that moves something on can be held."
  - `TestGoDecision`: Go on a held question moves the ticket and writes one `decision.resumed` event. Go on an answered, unheld decision is refused with "That isn't on hold." Go by a non-owner, through MCP unrelayed, or in an archived project gets the answer's refusals.
  - `TestGoMovesOnlyBacklogTickets`: Review Focus 2.
  - `TestEveryEventKindHasWording` and `TestEveryEventKindHasIcon` pass with the new kind.
- [ ] **Step 2:** `make gen` (the migration and queries), then `go test ./internal/core/... ./internal/db/...`; expect FAIL.
- [ ] **Step 3: Implement.**
  - `AnswerDecision` reads `ListStepTickets` for its decision inside the tx and calls `StepFor`.
  - Moving on places each `Move` ticket with `q.PlaceTicket` at `MaxPositionInStatus + positionStep` of `FirstStatusInCategory(todo)`, writing no second event.
  - `GoDecision` re-reads the tickets and moves only those still in the backlog group.
- [ ] **Step 4:** Rerun Step 2, then the gate; PASS.
- [ ] **Step 5:** Commit `Core: an answer moves on or holds; Go resumes a hold (VAQ-222)`.

### Task 2: Readiness, the fifth reason

**Files:** `internal/readiness/readiness.go`:
- Add `OnHold = "Approved, on hold. Press Go."` and `ActionGo = "go"`.
- `Reasons` gains it.
- `answer` gains `held`.
- In `check` and in `covered`, the held check comes after the stale and unchecked checks.

Also `cmd/vaquero/cli_cmds.go` printTicket: the `go` action prints `Go with: vaquero decision go ID`, not "Ask with". Then `internal/web/handlers/approvals.go`: `asks` stays false for `go`, and `readinessView` carries the held decision's id for the Go button. Tests: `internal/readiness/readiness_test.go` (`TestReasons` gets five), `internal/web/handlers/readiness_test.go`, `internal/board` focus tests.

- [ ] **Step 1: Failing tests.**
  - `TestHeldApprovalNotReady`: an own held approval gives "Approved, on hold. Press Go." with action `go`. An epic's held approval gives the same with `Epic` set.
  - `TestHeldButStale`: Review Focus 4.
  - `TestLatestHeldWins`: an older unheld Approve plus a newer held one reads on hold (ruling 7).
  - `TestHoldThenGoReady`: Go makes it ready.
  - `TestReasons` lists five.
  - The ticket CLI prints "Go with".
- [ ] **Step 2:** `go test ./internal/readiness/ ./internal/web/handlers/ ./cmd/vaquero/ ./internal/board/`; FAIL.
- [ ] **Step 3:** Implement. Help: agent-workflow.md's Readiness list gains the fifth reason.
- [ ] **Step 4:** Gate; PASS.
- [ ] **Step 5:** Commit `Readiness: a held approval reads on hold (VAQ-222)`. Proposed CLAUDE.md wording: the Approvals invariant's reasons become five, with "Approved, on hold. Press Go." and action `go`, and `readiness` "`Reasons` lists the five forms".

### Task 3: The needs-a-plan queue

**Files:** `internal/web/handlers/api_claims.go` (`APIReady` reads `work`: `build` (default) or `plan`, anything else a 422 "Use build or plan."; new `PlanTickets(r, d, project, limit) ([]api.TicketSummary, error)`), `cmd/vaquero/cli_claims.go` (`--plan`), `internal/mcpserver/tools.go` (`readyArgs.Work`), `internal/workflow/prompts/plan.md`, help (`agents-and-claims.md` "The ready queue", `api.md`, `cli.md`, `mcp.md`, `agent-workflow.md`). Test: `internal/web/handlers/plan_queue_test.go`.

**Interfaces:** `PlanTickets` lists, per the design's queue section and ruling 8:
- Workflow-on, non-archived projects only.
- Todo tickets whose reason is ask, changed or epic-changed, never "Can't check its files".
- Keyed by `Readiness.Epic` when set, else the ticket, deduped.
- Exclusions on the ticket to plan: not assigned, not claimed, not done or cancelled, no open plan approval, no open question naming it.
- Oldest `updated_at` first.

- [ ] **Step 1: Failing tests.**
  - `TestPlanQueue`: a todo with no plan is listed.
  - Excluded: one with an open plan approval, one with an open question, a claimed one, a "Can't check its files" one, and a workflow-off project's todo.
  - Two children of an unplanned backlog epic list the epic once.
  - A ticket reading "Changed since approval: the plan. Ask again." is listed.
  - `work=plan` on a workflow-off project is empty. `work=bogus` is a 422.
  - `TestWorkflowOffUnchanged` passes unchanged.
- [ ] **Step 2:** `go test ./internal/web/handlers/ -run 'PlanQueue|WorkflowOff' ./cmd/vaquero/ ./internal/help/`; FAIL.
- [ ] **Step 3:** Implement with one `readiness.CheckAll` batch over the candidate todos, plus one read of the epics.
  - `plan.md`: with no ticket given, take the first from `ready_tickets` with `work: "plan"`. Make the `ticket` arg `required: false`, keeping "never claim or move".
- [ ] **Step 4:** Gate; PASS (`TestWorkflowTextsNameOnlyWhatExists`, `TestWorkflowPromptsDocumented`).
- [ ] **Step 5:** Commit `Agents: ready lists planning work with work=plan (VAQ-222)`.

### Task 4: API, CLI and MCP for move on, hold and Go

**Files:**
- `internal/web/handlers/api_decisions.go`:
  - The answer body gains `move_on *bool`. With nil, where the pair applies, it holds (ruling 1).
  - Add `APIDecisionGo` (`POST /api/v1/decisions/{id}/go`, body `{words}`, relayed like answers).
  - `?state=held` is answered from `held = 1` (a special case; `DecisionStates()` is unchanged).
  - The DTO gains `held`.
- `internal/api/types.go` (`Decision.Held bool`), `internal/web/router.go`.
- `cmd/vaquero/cli_decisions.go`:
  - `answer` gains `--move-on` and `--hold`. Where the pair applies, exactly one is required, else exit 2 with "Say --move-on or --hold."; where no pair applies, both are refused.
  - Add the `go ID` verb.
  - `show` prints "On hold: Go with vaquero decision go ID".
  - The pair check reads the decision first (`GET`), using the API's new `step` field: the DTO gains `step: {applies, label}` from `StepFor` with option "".
- `internal/mcpserver/tools.go`: `answer_decision` gains `move_on` (the body becomes `map[string]any`), and a new tool `go_decision`.
- Help: api.md, cli.md, mcp.md rows.

Tests: `api_decisions_test.go`, `cmd/vaquero/cli_decisions_test.go`, `mcp_test.go` (`frozenTools` + `go_decision`).

- [ ] **Step 1: Failing tests.**
  - API:
    - `move_on: true` moves the ticket.
    - `false` holds.
    - Absent on a plan approval holds (Review Focus 1).
    - Absent on a question with no step answers plainly.
    - `go` resumes a held decision.
    - `state=held` lists it.
    - `state=pending` is still a 422.
  - CLI: `answer ID Approve` with neither flag exits 2, and `--hold` holds. `go` prints "Resumed ID." and `show` prints the On hold line.
  - MCP: `answer_decision` without `move_on` holds an approval, and `go_decision` resumes it as a relay.
- [ ] **Step 2:** Run the three packages; FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Gate; PASS (`TestAPIRoutesDocumented`, `TestMCPToolsDocumented`, `TestCLICommandsDocumented`).
- [ ] **Step 5:** Commit `API, CLI, MCP: move on, hold and go (VAQ-222)`. Proposed CLAUDE.md wording: the tool count goes up by one, with `go_decision`; the `decision` CLI line gains `--move-on`/`--hold` and `go`.

### Task 5: The web: the pair, On hold, Go, keys

**Files:**
- `internal/web/handlers/inbox.go`:
  - `readCardData` adds one `ListStepTickets` read plus the projects' workflow flag. `ListProjectKeysByIDs` gains `workflow`, or a sibling query does.
  - `buildCard` sets `Step`.
  - `InboxAnswer`: the pair is applied by form shape; see Step 3.
  - Add `InboxGo` (`POST /inbox/{id}/go`).
  - `inboxView` gains the On hold group from `ListHeldDecisions`, under the same project and kind filters.
  - `DecisionLink` points a held decision at its On hold card.
  - `ticketDecisionCards` adds the ticket's held decisions.
- `internal/web/templates/inbox.go`:
  - `DecisionCardView` gains `Step core.Step`-like fields (`StepLabel string`, `Pair bool`) and `Held bool`.
  - Add `cardGoURL`.
  - `InboxView` gains `Held []DecisionCardView`, and `empty()` counts it.
- `internal/web/templates/inbox.templ` (the pair buttons, the held card's Go, the On hold section), `internal/web/templates/helpers.go` (shortcuts: Shift+1–9), `internal/web/static/js/app.js` (the inbox keydown), `internal/web/router.go`, help (`inbox.md`, `keyboard-shortcuts.md`).

Tests: `internal/web/handlers/inbox_test.go`, `internal/e2e/inbox_test.go`.

- [ ] **Step 1: Failing tests.**
  - Handlers:
    - The last question's card has two buttons per option, labelled "{option}, move to Todo" and "{option}, hold". The recommended option's move-on button is filled.
    - A non-last question's card has one button per option.
    - A workflow-off project's card has one button per option.
    - Posting `option` with `pair=1` moves on. Posting `hold` holds and toasts "Answered and held. Press Go when it should go ahead." without htmx.
    - A post with `option` and no `pair` where a step applies holds (Review Focus 1).
    - On hold lists the held decision and Answered today doesn't (Review Focus 5).
    - Go removes it from On hold.
    - `GET /decisions/{id}` for a held decision redirects to `/inbox#decision-{id}`.
    - The ticket page shows a held card with Go, workflow on.
  - e2e at 375, 768 and 1280 px, light and dark:
    - Clicking "…, move to Todo" moves the ticket.
    - `1` moves on, Shift+`1` holds.
    - Go on the On hold card resumes it, and focus goes to the next card.
    - No sideways scroll.
- [ ] **Step 2:** Handler tests, then `VQ_E2E_REQUIRE_CHROME=1 go test -tags e2e -run 'Inbox|TicketDecision' ./internal/e2e/`; FAIL.
- [ ] **Step 3: Implement.**
  - Each move-on button is `name="option" value={label}` with `data-option={k}`; the form carries a hidden `pair=1`.
  - Each hold button is `name="hold" value={label}` with `data-option-hold={k}`.
  - The handler reads `hold` (hold that label) or `option` with `pair` (move on). It reads `option` without `pair` as ruling 1: hold where the step applies, else a plain answer.
  - app.js: `ev.shiftKey` with `ev.code` `Digit1`–`Digit9` clicks `[data-option-hold]`; a plain digit clicks `[data-option]`, as today.
  - Help: inbox.md's keys paragraph and an "On hold" section; keyboard-shortcuts gains "Shift+1–9".
- [ ] **Step 4:** Gate, full e2e, and `-count=5 -run TestInbox`; PASS.
- [ ] **Step 5:** Commit `Web: the move-on and hold pair, the On hold group and Go (VAQ-222)`. Proposed CLAUDE.md wording covers the inbox's groups, the card's pair attributes, `/inbox/{id}/go`, and app.js's Shift keys.

## Finish

Whole-branch review on the most capable model, one fix wave, and the controller's CLAUDE.md edits. Gate, `make ci` and e2e on the head. Then ask the merge approval on VAQ-222 and stop.
