# Move on or hold: what happens after the owner answers

Status: draft for the owner's approval. Builds on the owner's seat spec (`2026-11-27-owner-seat-design.md`) and the direction reset's one simple rule (`2026-11-26-direction-reset.md`).

## Why

Run T made questions and approvals answerable in place. Nothing in the web says what comes next once the owner has answered. A ticket in Needs decision whose questions are all answered drops out of the inbox, and its page offers nothing. Moving it to Todo is a separate step done somewhere else. A Todo with no plan isn't ready, and no agent is asked to plan it. Today the owner falls back on comments ("confirm") or the CLI, which is what the owner's seat was meant to end.

The owner's answer, in their own words: answering the last question is a binary choice, "yes and move to the natural next step" or "yes and hold for now". The same pair applies to approvals. Moving on means an agent takes the next step: it plans the ticket, builds it, merges or releases.

## Goals

- Answering the last open question on a ticket, or answering an approval, offers two buttons per option: **{option}, move on** and **{option}, hold**. Each button names where moving on goes ("One colour, move to Todo"; "Approve, build it"; "Approve, merge"; "Approve, release").
- **Move on** records the answer and takes the next step in the same click:
  - A question: the ticket goes from its backlog-group status to Todo, and joins the agents' **needs a plan** queue.
  - A plan approval: the ticket is ready, and agents build it.
  - A merge or release approval: the agent that asked goes ahead.
- **Hold** records the same answer and stops there. The ticket's page, and the inbox's new **On hold** group, show one **Go** button that takes the step later. It is the same step moving on would have taken.
- Agents find planning work the way they find building work, through the same ready call, so moving on is enough to get a ticket planned.

## Non-goals

- Launching agents. Agents still pull work (direction reset); moving on makes the work visible to them, and nothing starts a session.
- Holding tickets for reasons other than an answer. A hold is always "I answered this, but not yet". Statuses stay as they are, and no ticket-level flag is added (approach C was rejected).
- Changing what approving means. The one simple rule stands: Approve is the only approving option, and pins and staleness are unchanged.

## Anti-goals

- A second button on every card. The pair shows only where moving on does something (see "When the pair shows"). Otherwise a card keeps one button per option, as today.
- A hold that is easy to forget. Every live hold is listed in the inbox until it is cleared.
- A hold that silently blocks. A held plan approval reads as its own readiness reason with its action, never as "not ready" with no why.

## Approaches considered

- **A. Hold is a status** ("On hold" in the backlog group; Go moves to Todo). It needs no new queue logic, but it can't hold a merge or release approval without moving an in-review ticket out of review, so holds would work two ways.
- **B. Hold belongs to the answer (chosen by the owner).** A decision answered with hold is recorded as answered and held. Go clears the hold and takes the step. One rule covers questions and all three approval kinds, and statuses are untouched.
- **C. Hold is a flag on the ticket.** It can hold anything, but it is a second way to say "not now" beside statuses, and it holds more than the owner asked for.

## The design

### Data

- Migration `0016_hold.sql` adds `decisions.held` (INTEGER, 0 or 1, default 0). Data survives upgrades; the column is additive.
- `coreseed` gains a held question and a held approval, so the next release's fixture (`make fixture` at release) carries them; released fixtures are never touched.

### Core

- `Answer` gains `Hold bool` (amended at planning: Go's zero value can't tell an unsent move-on from a false one). False is today's behaviour, moving on; true holds where the pair applies and is refused elsewhere ("Only an answer that moves something on can be held."). Ruling 1, that an unsaid choice holds, is applied by each surface (web, API, CLI, MCP) before it calls core.
- **When the pair applies** (`core.MoveOnStep(decision, tickets) (Step, bool)`, also used by the templates to label the buttons):
  - A **question** on a project with the workflow on, when, after this answer, no other open question names the ticket, and the ticket is in a status of the backlog category. Step: move to the project's first todo status. With several tickets named, the step is for each named ticket that meets both conditions, and the button reads "move to Todo" when any does.
  - A **plan approval** answered Approve, workflow on. Step: none to write; readiness counts the approval only when it isn't held. Label "build it".
  - A **merge** or **release** approval answered Approve, workflow on. Step: none to write; the asking agent reads the answer and acts when it isn't held. Labels "merge" and "release".
  - The pair needs the workflow on for every kind: workflow off behaves exactly as before (CLAUDE.md), so its answers never hold and it has no On hold entries.
  - An open plan approval on the ticket doesn't stop a question's move-on: the ticket still goes to Todo, and the queue leaves it out because its approval is already asked.
  - Any other answer (Request changes, a ruling, a workflow-off project) shows one button per option, as today.
- `AnswerDecision` with the pair applying and `Hold` false writes the answer and, for a question, moves each qualifying ticket to Todo (version raised, `status_changed_at` set, end of column), in one transaction and one `decision.answered` event. Its payload gains `moved: [{ticket_id, from_status, to_status}]` and `held: false`. With `Hold` true it writes `held = 1` and `held: true`. The ticket's history shows the move through the event's `ticket_ids` (`event_tickets`), worded "answered … and moved VAQ-N to Todo".
- `GoDecision(ctx, owner, decisionID, by Answer-like relay fields)` clears `held`, and for a question takes the step as it stands now: tickets still in a backlog-group status move to Todo, and tickets the owner moved meanwhile are left alone. It writes one `decision.resumed` event (payload `decision_id`, `kind`, `moved`). It follows the answer's rules: owner only; a relay through MCP needs `--agent` and the owner's words; an archived project refuses. It refuses a decision that isn't answered and held: "That isn't on hold."
- Go carries no option. Relayed, its words are the owner's instruction quoted ("go ahead"), required as for an answer.
- Go re-checks nothing for a merge or release approval: the asking agent checks the branch before acting, as it does today (merge and release approvals pin the branch head from run C, VAQ-137).
- `WithdrawDecision` of a held decision isn't possible (it's answered). An answered approval stays final; a held one can only be resumed.

### Readiness

- A fifth reason, **"Approved, on hold. Press Go."**, with action `go`, for a ticket whose approval (its own or its epic's) is current but held. Staleness is checked first: a held approval that went stale reads "Changed since approval: … Ask again.", as today. `Reasons` lists five forms, and CLAUDE.md's rule text names five.
- `Readiness.Epic` names the epic when the held approval is the epic's.
- The approval readiness uses is still the latest answered one. When the latest is held, the ticket reads on hold even if an older approval wasn't held: the newest answer is the owner's latest word.

### The needs-a-plan queue

- `GET /api/v1/ready?work=plan` (CLI `vaquero ready KEY --plan`, MCP `ready_tickets` with `work: "plan"`) lists the tickets to plan, oldest change first:
  - Workflow-on projects only.
  - Todo tickets whose reason is "Ask for plan approval.", "Changed since approval: …" or "Its epic changed since approval: …", keyed by where to ask: `Readiness.Epic` when set, else the ticket. "Can't check its files" is never planning work, even with its `ask_again` action, and is left out. The list is deduped, so an unplanned epic appears once for all its children.
  - The exclusions apply to the ticket to plan (the epic, for an epic-keyed entry): unassigned, unclaimed, not done or cancelled, no open plan approval and no open question naming it. An open question means the plan waits on the owner. An epic may be in any other status; it is listed because a todo under it needs its plan.
- `work=build` is the default and today's answer, unchanged.
- **Ruling (controller's call):** planning takes no claim. A claim moves a todo to In progress, which would make planning look like building. Two agents may plan the same ticket at once; the second `save_plan` is refused as stale, and that is accepted while the owner runs one planner. A planning lease is left for when it bites.
- The `plan` prompt says to take its ticket from `ready_tickets` with `work: "plan"` when none is given. It still never claims or moves.

### The web

- **Cards** (`DecisionCard`, inbox and ticket page): where the pair applies, each option has two buttons, `{option}, {step}` and `{option}, hold`, posting `move_on=1` or `move_on=0` to `/inbox/{id}/answer`. A post without `move_on` where the pair applies (a card drawn before the upgrade) holds, as ruling 1 says, and its toast says so: "Answered and held. Press Go when it should go ahead." The recommended option's move-on button is the filled one. Keys: `1`–`9` choose the option and move on; Shift+`1`–`9` choose it and hold. Both are listed in the shortcuts dialog and the inbox article.
- **On hold** group in the inbox, after Decide: every held decision in non-archived projects, oldest first, as a short card: the question, the answer, "held 2h ago", and **Go: {step}** (`POST /inbox/{id}/go`). It doesn't count toward the sidebar's Inbox count (holds are deliberate; controller's call).
- **The ticket page** shows held decisions naming the ticket above its open cards, with the same Go button. When run B's lifecycle strip (VAQ-174) lands, its Plan cell shows a held plan approval as "rev 1 · approved, on hold" in the Plan cell, with Go.
- `GET /decisions/{id}` for a held decision opens the inbox at its On hold card.
- Workflow off: unchanged. No pair, no On hold entries, `TestWorkflowOffUnchanged` holds.

### API, CLI, MCP

- API: the answer body takes `move_on` (bool); a decision answer carries `held` (bool); `POST /api/v1/decisions/{id}/go`; `GET /decisions?state=held`.
- CLI: `vaquero decision answer ID OPTION [--move-on | --hold]` (where the pair applies, one of them is required, else exit 2 naming both; elsewhere both are refused), `vaquero decision go ID`, and `decision show` prints "On hold: Go with vaquero decision go ID".
- MCP: `answer_decision` takes `move_on`; a new `go_decision` tool (relayed, like answers).
- Help: inbox, agent-workflow (the fifth reason, the needs-a-plan queue), cli, api and mcp articles; the tests already require each line.

### Rulings in this design (each the controller's call, for the owner to overrule)

1. An answer from any surface (web, API, CLI, MCP) to a plan, merge or release approval that doesn't say `move_on` holds. A silent "go" from an old client would start work the owner didn't release; holding costs one Go click.
2. A question's move-on moves only tickets in a backlog-group status; a Todo or later ticket is never moved by it.
3. Holds don't count in the sidebar's Inbox count.
4. Planning takes no claim (see the queue).
5. Go on a question re-checks the tickets as they are now, and moves only those still in the backlog group.
6. The pair needs the workflow on, for every kind.
7. When the latest answered plan approval is held, readiness reads on hold, even with an older approval that wasn't.
8. "Can't check its files" never puts a ticket in the planning queue; the queue's exclusions apply to the ticket to plan (the epic for an epic-keyed entry).
9. A relayed Go quotes the owner's instruction; Go re-checks nothing for merge and release approvals.
10. This design builds nothing in the lifecycle strip; VAQ-174 draws the held state when it lands.

## Left to the builder

- Markup and copy within the copy rules: sentence case, the step named on the button.
- Query shapes for the queue and the On hold group, kept to a fixed number of reads (as `decisionCards` does).
- How `MoveOnStep` is shared between core and templates (core owns the rule; templates call it through the handler's view).
- Tests: core (the pair's conditions, one event, `moved`, the Go refusals), readiness (the fifth reason after staleness), the queue (dedupe by epic, open questions exclude), handlers (the buttons, `move_on`, Go), e2e (click and key, light and dark, 375 px), and the fixture.
