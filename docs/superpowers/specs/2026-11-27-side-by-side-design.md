# Side by side: the web pane beside a terminal session (VAQ-230)

Owner design session, 2026-11-27, with browser mockups on real VAQ data (`.superpowers/brainstorm/`, not committed). Run Y (VAQ-229). Builds on the direction reset (`2026-11-26-direction-reset.md`) and the owner's seat (`2026-11-27-owner-seat-design.md`), and amends both where they say so below. The owner's eight choices are decisions on VAQ-229; this document gates VAQ-232 (Work this) and VAQ-233 (the Now panel).

## Intent

The owner's baseline use of Vaquero is the web pane at about half a screen, beside a CLI coding agent session in an editor's terminal. Sessions do the heavy lifting on the owner's own subscription. Vaquero holds the shared state, so sessions never contend over the repo or a worktree.

The pane's job is **watching, deciding and steering**. Long reading stays a link away. Today the pane says almost nothing about the session beside it: Focus shows the ticket's number and title under In flight and leaves most of the page empty. Handing a ticket to a session means typing its key and the right prompt from memory.

## Amendments

- **To the direction reset (decision 12, the live view):** the live view is designed for the pane first and the wall second. VAQ-176 is the Now panel grown up (already in its description).
- **To the owner's seat (the shell):** the sidebar gains a **Now** group between Activity and Projects. Focus's In flight lane becomes **Working now** when sessions are live.
- Every surface here works from 640 px. At 640 px the sidebar is the drawer the seat spec gives below `md`.

## Goals

- At a glance, from any page: which sessions are live, what each is on, and which wait on the owner.
- On Focus: what each session is doing, on which branch, what changed last, and what it needs from the owner, with the answer one click away when the answer belongs in the pane.
- From any ticket the owner is looking at, the exact line to hand it to a terminal session.

## Non-goals

- Starting or stopping sessions from the pane (VAQ-189).
- The live view's flow counts, stream and wall mode (VAQ-176, run X).
- The work log (VAQ-182) and runs (VAQ-137). The Now panel shows their data once they land and doesn't wait for them.
- Notifications outside the pane.

## Anti-goals

- A concept a new user must learn before their first ticket. With no session live, every page looks as it does today.
- A count the owner can't act on from the pane. A terminal wait isn't in the Inbox count.
- A pasted line the owner didn't see before pasting it.
- Stored samples. Everything is read from live sessions and recent events.

## Approaches considered

**Where the sessions show** (owner chose B plus C):

- A: a strip on every page.
- B: a Now group in the sidebar, one row per session.
- C: a Working now lane on Focus.

A holds only one line per session and competes with every page's top bar. B alone hides behind the drawer at 640 px, and C alone shows only on Focus. B plus C gives a glance anywhere at desk width and the detail on Focus, and at 640 px Focus is where the owner looks anyway.

**How much a session says on Focus** (owner chose B):

- A: one 28 px row, with the doing line and the wait sharing one cut-off line.
- B: a short block: ticket, branch, doing, last change, and the wait on a line of its own.

**How Work this shows the line** (owner chose A):

- A: the line visible with Copy.
- B: a button that names the step and copies, the line seen only in a toast.

A was chosen because the owner sees what will be pasted into an agent's terminal.

**How it's built** (one sensible way, the controller's call): server-rendered parts on run Y's `sessions` table, refreshed by the existing event stream.

- Polling from the page duplicates the stream.
- A separate `/now` page is the live view's job.
- Building the Work this line in the browser would duplicate the readiness rules, so the server decides it.

## The design

### What the Now panel needs from run Y's sessions (controller's call)

Run Y's migration 0017 is unreleased, so VAQ-233's plan extends it in the same run rather than adding a migration:

- **`active_at`:** the last time the session did anything: an event, a tool call, a hook other than a stop, or a change to its doing line. Heartbeats don't count. Quiet reads this.
- **`waiting_since`:** set when a wait begins and cleared when it ends. Wait ages and the sidebar's order read this.
- **The current branch:** the bridge re-reads it through `gitread` on each 30 s touch, so the block shows the branch the session is on now, not the one it started on. A changed branch counts as a session change.
- **The session's id, not its name, in `events.meta`:** names are reused after a session ends. Add an index for reading a session's newest event, so "last:" is one read for all blocks.

### Session states

A live session (run Y, VAQ-234) is in exactly one state:

| State | When | Dot (token) | Sidebar end text |
|---|---|---|---|
| Waiting on you (decision) | Its last wait named an open decision the owner can answer: `wait DECISION`, or `--for-me` while a decision it asked is open. The state lasts while the decision is open and the session is live, not only while a wait request is held, so it doesn't flicker between requests | `accent` | "you" |
| Waiting on you (terminal) | A hook reported a stop for input or a permission prompt, and nothing has run since. A stop while a decision wait is live stays "decision" (the table's order) | `accent` | "terminal" |
| Quiet | `active_at` older than 30 minutes (the live view's rule) | `warn` | how long quiet |
| Working | Anything else | `muted` | how long live (`1h`, `12m`) |

- The states take precedence in the table's order.
- A **lapsed** session (no touch for 2 minutes, run Y's rule) leaves Now. Its claim lapse already shows in the inbox's Check group.
- "How long" uses `timefmt` short forms.
- A session waiting with `--ready TICKET` is working, not waiting on the owner. Readiness tells the owner what that ticket needs.

### The sidebar's Now group (VAQ-233)

```
NOW                          3
● claude     222          1h
● claude-2   229         you
● claude-3   238    terminal
```

- **Placement:** between Activity and Projects. The heading reads "Now" with the count of live sessions. Shown only when at least one session is live.
- **Rows:** one 26 px row per live session across every non-archived project. Each has:
  - the state dot;
  - the session's name;
  - the ticket number in `font-mono` `muted`: the ticket it claims, else the ticket it waits on, else none;
  - the end text.
- **Order:** waiting on you first (decision, then terminal), then quiet, then working; within each, the longest waiting or longest live first.
- **Project:** a session belongs to the project it claims or waits on. Without one, it belongs to every non-archived project whose `repo_path` holds its worktree; projects can share a repo.
- **Click:**
  - With a ticket, the row opens that ticket's project Focus, scrolled to the session's block (`#session-{name}`).
  - Without a ticket, it opens the Focus of the session's project (from its repo).
  - Without a project, it does nothing (a plain row, not a link).
- **Live updates:** read in the sidebar's existing lazy load (`templates.NavOf`, through `nav.go`'s loader), only when a full page renders. The group is its own live part (`data-live`, `hx-trigger="vq:change"`, a small fragment route), so it updates without a reload.
- **Below `md`:** it lives inside the drawer like the rest of the sidebar.

### Focus's Working now lane (VAQ-233)

```
WORKING NOW · 3
● claude    VAQ-222  Move on or hold: what happens after the owner answers   1h 12m
  move-on-or-hold · Task 1 of 5: schema, step rule, core
  last: commit "Core: an answer can hold" 4m ago
● claude-2  VAQ-229  Run Y: side by side, the terminal session and…          22m
  Waiting on you: plan approval   [Answer]                                  6m
● claude-3  VAQ-238  Readiness: an epic reads ready while…                   40m
  Waiting on you in the terminal                                            2m
IN REVIEW · 0
```

- **When it shows:** while at least one live session is in this project (by its repo, or by the ticket it claims or waits on), Focus's In flight lane becomes **Working now · N**.
  - It is the first and widest lane: about 1.6 times the others at 960 px and up.
  - In-review tickets follow under an **In review · N** heading.
  - In-progress tickets no live session claims are listed after the sessions, under **In progress · N**, as today's rows.
  - With no live session, the lane is exactly today's In flight.
- **One block per session:**
  - **Line 1:** dot, name (600 weight), ticket key, title cut with an ellipsis, and how long live, right-aligned.
  - **Line 2,** when working or quiet: branch (`font-mono`) · the doing line. With the work log (VAQ-182), the newest entry replaces the doing line when newer.
  - **Line 3,** at 1100 px and up: "last:" and the session's newest event or commit with its age. Commits are read from the session's branch through `gitread` when the project has a repo, and loaded after the page as the Commits section is, so git never slows Focus.
  - **Line 2 when waiting:** in `accent`, "Waiting on you: {decision kind and subject}" with an **Answer** button, which opens `/decisions/{id}` (the inbox card); or "Waiting on you in the terminal" with no button. Then the wait's age, right-aligned.
  - **Quiet:** line 1's dot is `warn` and line 2 ends "quiet for 34m".
- **At 640 px:** the lanes stack and Working now comes first. Line 3 is left out, and titles cut sooner.
- **Live updates:** the lane is part of Focus's existing live part, `#focus`. A session state change makes the stream send `change` (run Y), so the fragment refreshes.
- **Anchor:** each block carries `id="session-{name}"` for the sidebar's links.

### Work this (VAQ-232)

```
Work this in your terminal
[ /mcp__vaquero__work VAQ-231                      | Copy ]
or vaquero workflow work --ticket VAQ-231
```

- **The step,** decided on the server from the ticket's readiness and claim, with one rule shared with the queue (controller's call):
  - **Plan it:** exactly the tickets the needs-a-plan queue (VAQ-222, `ready?work=plan`) would list, keyed as it keys them (`Readiness.Epic` when set), through the queue's own predicate. Backlog tickets and "Can't check its files" are not planning work there, so not here either.
  - **Work it:** a ready ticket.
  - **Continue it:** an in-progress ticket with no live claim.
  - **Nothing:** any other ticket: done, cancelled, waiting on the owner, approved but on hold (VAQ-222's Go is the control there), or a workflow-off project with nothing to plan. No control is shown.
  - **A live claim with no live session** (a session ended but its lease runs on): no line. Instead, today's claim note ("Claimed by claude until 12:15 UTC"); Continue it appears when the claim lapses or is given up.
- **The line:** the harness's prompt form, then the plain command under it:
  - `/mcp__vaquero__{prompt} {KEY}`, with the prompt's argument as the MCP prompt takes it;
  - `vaquero workflow {prompt} --ticket {KEY}`.
  - Until the `work` prompt exists (VAQ-183, run V), Work it and Continue it show a sentence to paste to the agent instead: "Claim VAQ-231 with claim_ticket and work it." The agent claims through its own MCP connection, so the claim is the agent's, not the owner's; a bare `vaquero claim` line would act as the owner. There is no plain-command line until then. Swapping to the prompt is VAQ-183's job.
- **When a session holds it:** a ticket that a live session claims or waits on shows, in place of the line, "{dot} **claude-2** is working on this · {branch} · 22m", or "is waiting on you", linking the session's Focus block.
- **Where:**
  - **The ticket page:** a row under the field bar, labelled "Work this in your terminal". When the lifecycle strip lands (VAQ-174, run V), it sits under the strip.
  - **Focus's Next rows:** the line and a copy icon show on hover and on keyboard focus. The row itself still opens the ticket.
  - **Not on inbox cards** (controller's call, changed from the session's proposal). An answered card leaves the list and focus moves to the next card (VAQ-219); a lingering confirmation would fight that. A session waiting on the decision wakes by itself. Otherwise the ticket's page and Focus offer the line for the step the answer led to.
- **Copying:**
  - Copy writes the line through `navigator.clipboard` in `app.js` and shows the toast "Copied." No inline script.
  - Without JS, or when the clipboard is refused, the line stays selectable text and Copy selects it.
  - On the ticket page, `y` copies the line (to add to the keyboard-shortcuts article).

### Alerts

- A terminal wait shows in Now and on Focus only.
- The Inbox count stays the Decide and Review lists' count: the inbox counts what can be answered in the pane, and Claude Code already notifies in the terminal.
- No browser notifications, no sound, no title change.

## Constraints

- Theme tokens only. Dots in `muted`, `accent`, `warn`. Rows 26 px (sidebar) and 28 px (lines). Type and spacing from the seat spec's scale.
- CSP: no inline script or style. Copy, hover reveal and anchors live in `app.js`.
- Live parts follow the busy rule (VAQ-210): a refresh waits while a field has focus or a pointer is down.
- Workflow off: Now and Working now still show sessions, because presence isn't a workflow feature. Work this offers only Work it and Continue it there, since there is nothing to plan, and `TestWorkflowOffUnchanged`'s answers are untouched. Sessions are not in those goldens; with no session the pages are byte-identical.
- Help:
  - the agents-and-claims article describes sessions, Now and Working now;
  - `keyboard-shortcuts` lists `y`;
  - getting-started describes the Now group.
- Copy (exact): "Now", "Working now", "Waiting on you: {what}", "Waiting on you in the terminal", "quiet for {age}", "Work this in your terminal", "is working on this", "Copied."
- e2e: 640, 960 and 1280 px, light and dark; copy with the clipboard granted and refused; a session state change refreshes the sidebar and Focus.

## Left to the builder

- The fragment route's name for the Now group, and how the sidebar's loader shares the query with Focus.
- The query shape. It is a fixed number of reads for any number of sessions, like `LoadProjectStats`.
- Markup within the sketches. The exact cut-off points for titles at each width.
- How the "last:" line's commit is read, as long as it loads after the page.
