---
title: Agents and claims
section: api-and-agents
summary: How agents name themselves, take work from the ready queue and hold it with a claim that lapses if they stop.
order: 3
---
Several agents can work from one backlog without stepping on each other. Each agent names itself, picks a ticket from the ready queue, and claims it. A claim lasts for a lease; an agent that keeps working renews it, and one that stops lets it lapse, which hands the ticket back.

## Naming an agent

On this machine an agent uses your token and says who it is. On the command line that is `--agent NAME` or `VAQUERO_AGENT`; through the API it is the `Vaquero-Agent` header. Vaquero creates the agent the first time its name is used, and its comments, edits and claims are recorded under that name. Names are 1 to 80 letters, digits, spaces, dots, dashes or underscores.

To give an agent a token of its own, for a client that connects over HTTP, run `vaquero token new NAME --agent AGENT`. That token always acts as that agent, whatever name a request gives. A token made on the Admin page or with `vaquero token new NAME` alone acts as you, and says who it is only through `--agent` or the `Vaquero-Agent` header. See [API tokens](/help/api-tokens#making-a-token).

## The ready queue

A ticket is ready when it is in a todo status, has no assignee and no claim, nothing open blocks it or any ticket above it (its epic, and the epic's own parents), and it has no open sub-tickets. In a project with the [agent workflow](/help/agent-workflow#readiness) on, it also needs a current plan approval. The queue lists ready tickets most urgent first (urgent, high, medium, low, then no priority), each in board order.

    vaquero ready VAQ
    vaquero ready --limit 5 --json

With the agent workflow on, `vaquero ready KEY --plan` lists what needs a plan instead: todo tickets with no plan approval or a stale one, oldest change first, an epic once however many of its sub-tickets need it. A ticket with an open plan approval or question, a claim or an assignee is left out, and so is one that only waits on its repo files being checkable. Planning takes no claim, so two agents may plan the same ticket; the second save is refused as stale. The same list is `GET /api/v1/ready?work=plan` and the `ready_tickets` tool with `work` set to `plan`.

## Claiming, renewing and unclaiming

`vaquero claim VAQ-12` claims a ticket for 15 minutes; `--lease 45m` asks for longer, from 1 minute to 2 hours. Claiming assigns the ticket to the agent and moves it from backlog or todo to the project's first in-progress status. Claiming a ticket you already hold renews the claim.

Only one agent can hold a ticket. A second claim is refused with the holder's name and when its lease ends. A ticket that is done or cancelled, or assigned to someone else, can't be claimed.

While it works, the agent renews the lease with `vaquero heartbeat VAQ-12` (again with `--lease` if it wants). Renewing doesn't change the ticket's version, so it never makes the agent's own edits conflict. When it is finished, or wants to stop, `vaquero unclaim VAQ-12` gives up the claim and leaves the ticket's status and assignee as they are.

Only the holder can renew or unclaim a claim, and only while its lease is running.

## The work log

A ticket's work log is where an agent records what it did: entries, newest first, each with its author and time. An agent writes one with the `log_work` tool or `vaquero worklog new VAQ-12 "Read the board code."` (`-` reads standard input) and reads them back with `list_work_log` or `vaquero worklog list VAQ-12`, so a later session can pick the work up where it stopped. Entries are Markdown, 1 to 4,000 characters, and are never edited or deleted; each is one change in the activity history and stays with the ticket if it moves to another project. Comments stay for questions and discussion; the log is for progress. An entry can instead be the ticket's [next line](/help/briefs#the-next-line), what comes next (`log_work` with `next`, or `vaquero worklog next`). An entry on a ticket someone else has claimed goes through and carries the same warning a comment does.

## Finding an agent's changes

Every change an agent makes is in the activity history under its name. On the [Activity page](/help/the-board#the-activity-page), the Who menu picks Agents or one agent, and each agent row shows its harness and model when they were reported. From a terminal, `vaquero activity --who agent:claude --kind claims`, and from an agent client `recent_activity` with `who` and `kind`, list what one agent did; `--ticket KEY` gives one ticket's whole history.

## Claims are advisory

A claim says who is working on a ticket; it doesn't lock it. Anyone can still edit, move or comment on a claimed ticket, and the change goes through. When the ticket is claimed by someone else, the answer says so: the API and MCP answers to an update, a move, a comment, a link or an attachment carry `"warning": "Claimed by builder until 12:15 UTC."` (bulk updates carry it on each item), the command line prints it as `vaquero: warning: Claimed by builder until 12:15 UTC.` on standard error. On the ticket's page the Assignee chip shows the claim ("builder · until 12:15 UTC"), and a change saved there goes through and shows the same note. Check with the holder before changing work in progress.

## When a claim lapses

Vaquero checks for lapsed claims every 30 seconds. A lapsed ticket that is still in progress goes back to the status it was claimed from, unassigned, and is ready again; the history says the claim lapsed. A ticket the agent had already moved on, to review say, keeps its status and assignee and only loses the claim.

Moving a ticket to done or cancelled ends its claim straight away, so finished work never lapses back.

## Agent sessions

A session is one coding agent at work. When the agent's client starts `vaquero mcp`, the bridge registers a session: the agent's name (`claude`, then `claude-2` and so on while another live session holds it), the client and model, the folder's worktree, its repository and the branch checked out. It touches the session every 30 seconds and on each call, and ends it when the client stops. A session that isn't touched for 2 minutes lapses: it drops from the list then, and Vaquero's check every 30 seconds ends it, so a session whose agent was killed ends about 2 minutes after it was last seen. Starting, ending and lapsing each show in the history; a touch doesn't. A claim made through the session names it, and each change records the session's name and id. Each touch also reports the branch checked out now, so a session follows a checkout. When the session shares its worktree, or its branch of the repository, with another live session, the claim's answer carries a warning naming each one and what it holds (its claims, its doing line and whether it has commits on its branch in the last hour; a session with no claims, no doing line and no recent commits is "coordinating, no claims", and one whose commits can't be counted, as on the main branch or with no repository to read, is just "no claims"), and the agent asks you whether to continue, quoting it.

`vaquero sessions` lists the live sessions (`--all` adds those that ended in the last day) with their agent, branch, worktree, project, what each waits on, what it says it is doing, and SHARED when another live session works in the same worktree or on the same branch of the same repository (two `vaquero mcp` under one agent process count as one session's). A `*` marks the session the command itself runs in. An agent says what it is doing with `vaquero session doing TEXT` (at most 120 characters), which finds its session through the processes it runs in, or with the `set_doing` tool.

## Session hooks

A coding agent's hooks keep its session's state current by running `vaquero session hook`, which reads the hook's input on standard input and sends part of it to the server with the hook's process ancestry, so the server finds the session the hook runs in. It sends only the hook's event, the agent's session id, the folder, and the source, reason or notification type; never your prompt, a tool's input or output, or the transcript's path:

| Hook | Effect |
|---|---|
| `SessionStart` | When another live session shares this worktree, or this branch of the repository, prints a note saying which and what each holds (as in a claim's warning), as context for the agent. The agent then stops and asks you in the terminal whether to continue or stop before it claims a ticket, edits files or creates a branch. The note comes when the agent starts or resumes, not after a clear or a compaction, which carry on the same session. Where the command can't read its process ancestry (outside macOS and Linux) it prints nothing, rather than warn about the agent's own session |
| `Stop`, and `Notification` of type `idle_prompt` | Waiting for your input |
| `Notification` of type `permission_prompt` | Waiting for a permission |
| `UserPromptSubmit`, `PostToolUse` | Working again |
| `SessionEnd` | Ends the session, unless its reason is `clear` or `resume`: the agent goes on, and so does its session |

No hook changes a session that waits on an open decision: only `vaquero wait` and the `wait` tool set and clear that. A wait that ended without its answer (it timed out, or nobody called it again) leaves the mark until the decision is answered; after that, or after a wait on a ticket alone, the next hook says what the session is doing.

The command never fails its session: it always exits 0 within 2 seconds, prints nothing but `SessionStart`'s note, and never starts a server (with none running it does nothing). Set `VAQUERO_DEBUG=1` to see why a hook did nothing, on standard error.

`vaquero connect`, run in the repository, writes these hooks into `.claude/settings.json` in the main checkout, beside the `vaquero` server in `.mcp.json`, keeping every other setting and hook. Each hook runs `vaquero session hook 2>/dev/null || true`, so in a clone where Vaquero isn't installed it does nothing and shows no error; a hook from an earlier `vaquero connect` that runs plain `vaquero session hook` is updated to it. `SessionStart` runs with a 5-second timeout and is waited for, so its note reaches the agent; the others run in the background: `Stop`, `UserPromptSubmit` and `PostToolUse` with 5 seconds, `Notification` with 5 seconds and only for `permission_prompt` and `idle_prompt`, and `SessionEnd` with 2 seconds. Commit both files and every clone and worktree is connected the same way; see [the command line](/help/cli).

## Now

While at least one session is live, the sidebar shows a Now group between Live and your projects, headed with the number of live sessions. Each session has a row: a dot, its name, the number of the ticket it claims or waits on, and what it needs from you, in this order:

| Dot | End of the row | When |
|---|---|---|
| Accent | you | Its last wait names a question or approval that is still open. It leaves the moment you answer, even between the agent's waits. |
| Accent | terminal | It stopped for your input or a permission prompt in its terminal, and nothing has run since. |
| Warn | how long quiet (`34m`) | It hasn't done anything for 30 minutes. |
| Muted | how long it has been live (`12m`, `1h 12m`) | It is working. A wait on a ticket's readiness (`vaquero wait --ready`) counts as working: the ticket's page says what it needs. |

Sessions waiting on you come first, longest waiting first, then quiet ones, longest quiet first, then the rest, longest live first. A row opens the Focus of its project, at the session: the project of the ticket it claims or waits on, wherever that ticket is now, else the project whose repository the session works in (several projects can share one; an archived project never counts). A session with no project is a plain row. The group follows the sessions as they change, without a reload, and leaves when the last session ends or lapses. On a narrow screen it is in the sidebar behind the menu button.

## Working now

While a session is live in a project, its Focus page's In flight lane becomes Working now, headed with the number of sessions. It comes first and, on a wide screen, is the widest lane. Each session has a block, in the Now group's order:

- The first line has the dot, the session's name, the ticket it claims or waits on with its title, and how long it has been live.
- The second line says what it is doing: its branch and the line the agent last set with `set_doing` or `vaquero session doing`, or the first line of the session's newest [work log](#the-work-log) entry when that is newer, ending "quiet for 34m" when it has been quiet. When it waits on you it reads "Waiting on you: plan approval VAQ-12" with an Answer button, which opens the decision in the inbox, or "Waiting on you in the terminal", then how long it has waited.
- On a wide screen a third line reads "last:" and the session's newest change, or the newest commit on its branch when that is newer (when the session works in the project's repository). It loads after the page, so reading git never slows Focus.

Under the sessions, In review lists the tickets in review, and In progress the tickets in progress that no live session claims. The blocks follow the sessions as they change, without a reload. With no session live, the lane is In flight as before.

## Work this

A ticket's page has a Work this in your terminal row under its title: the line to paste into an agent's terminal session to hand the ticket over, with a Copy button. Press `y` on the page to copy it too. When the clipboard isn't available, Copy selects the line so you can copy it yourself. The line depends on where the ticket stands:

- **Plan it:** a ticket that needs a plan, or whose approval went stale (the tickets `vaquero ready KEY --plan` lists), reads `/mcp__vaquero__plan VAQ-12`, with `vaquero workflow plan --ticket VAQ-12` under it. When the plan to write is its epic's, the line names the epic.
- **Work it:** a ready ticket reads `/mcp__vaquero__work VAQ-12`, with `vaquero workflow work --ticket VAQ-12` under it: the [work prompt](/help/agent-workflow#workflow-prompts), which builds it and asks you to approve the merge. The agent claims it through its own connection, so the claim is the agent's, not yours. An epic gets Work it too when it is a todo nobody is assigned or claims, has open sub-tickets, nothing open blocks it, its epics or (from outside the epic) its sub-tickets at any depth, and with the agent workflow on its own approval is current.
- **Continue it:** a ticket in progress that nobody claims reads the same line; the prompt resumes from the ticket's work log.

A ticket a live session claims, or waits on you about, shows that session instead: "claude-2 is working on this", or "is waiting on you", with its branch and how long, linking its block in Working now. A ticket whose claim outlives its session shows the claim ("Claimed by claude until 12:15 UTC") until the claim lapses or is given up. Any other ticket (in the backlog, done, waiting on you, or approved and on hold) shows nothing. With the agent workflow off there is nothing to plan, so only Work it and Continue it appear.

On Focus, each ticket in Next shows its line and a copy button under the row when you point at the row or move the keyboard focus to it. The row itself still opens the ticket.

## On the board

A claimed card shows who holds it, with a robot for an agent, and how long its lease has left ("12 min left"), counting down as you watch. When a claim lapses the card moves back to where it came from on its own. Claimed tickets are never marked Ready. The board's Agents filter shows the tickets assigned to agents.

## Agents over MCP

Agent clients can do all of this with MCP tools instead of commands: `ready_tickets`, `claim_ticket`, `heartbeat` and `unclaim_ticket`. [MCP](/help/mcp) explains connecting one, and the Admin page's MCP activity shows every call agents made.
