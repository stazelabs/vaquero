---
title: Agent workflow
section: api-and-agents
summary: The project setting for agent work: execution tiers and the tier map, plans, the decisions the owner answers, when a ticket is ready, and the workflow prompts.
order: 5
---
The agent workflow is a project setting for teams where agents do much of the building. It is off in a new project, and a project with it off works as it always has. Turn it on in the project's settings, under Workflow, or with `vaquero project edit KEY --workflow on`.

Only you, the owner, turn the workflow on or off and change the [tier map](#the-tier-map), acting yourself: a request made as an agent (with `--agent`, a `Vaquero-Agent` header, or through MCP) is refused with "Only the owner turns the agent workflow on or off." For the same reason an agent can't move a ticket out of a project with the workflow on into one with it off; only you can.

## Turning it on

With the workflow on, the Workflow page of the project's settings (`/p/{key}/settings/workflow`) offers to add two backlog statuses, Needs decision and Needs design, if the project lacks them. The workflow parks tickets there: one waiting on an answer from you, one that needs a spec or a plan first. Each is added at the end of the backlog category, as any new status is.

## Execution tiers

Tickets carry an execution tier when the agent workflow is on; the [tier map](#the-tier-map) names the model each tier uses in each harness. The tier says how much work a ticket is for whoever builds it:

- **design** is spec and plan work, done before anything is built;
- **light** is small and clear;
- **standard** is ordinary work;
- **heavy** is large or tricky.

With the workflow on, set it from the Tier chip on the ticket's field bar (its menu holds the model too), and see it there and on the ticket's card on the board. In any project, the command line (`vaquero ticket edit TICKET --tier standard`), the API (`"tier"` on a ticket) and the `create_ticket` and `update_ticket` tools set it too. A ticket may also name an exact model (`--model`, `"model"`), which overrides the tier map for that ticket.

## The tier map

The tier map names the model that works each tier, for each harness (the agent program doing the work): harness, then tier, then model. Over the API it is JSON:

```json
{
  "claude": {"design": "…", "light": "…", "standard": "…", "heavy": "…"}
}
```

Vaquero ships a default map, and the project's Workflow settings page shows the map in use as a form: a group for each harness with its name and a model for Design, Light, Standard and Heavy, and a blank group, "Add a harness", to add another. A tier left empty has no model for that harness; each harness needs at least one. Save workflow saves the map with the switch above it, and turning the workflow off keeps the map. Remove, beside a harness, asks first and then drops it. Use the defaults stores the shipped map again. A harness named twice, a model with no harness and a harness with no model are refused under their group, with what you typed kept, and a map holds at most 20 harnesses. Over the API, send `"tier_map"` in `PATCH /api/v1/projects/{key}`, or `null` for the default. The design tier normally takes the heavy model.

## Plans

A plan says how a ticket, or an epic and its sub-tickets, will be done. It lives in Vaquero beside the ticket, as a Markdown document, so agents can draft and revise it without touching the repository. Every revision is kept.

The ticket's page shows the current plan, with its revision, who wrote it and when; "Show changes" lists the lines changed since the revision before. Read and write plans with `vaquero plan show` and `vaquero plan save` (see [the command line](/help/cli)), the API's `/plan` routes (see [the API](/help/api#reading)) or the `get_plan` and `save_plan` tools.

You can write a plan on the ticket's page too: the Plan tab's Write a plan (Edit plan, once there is one) opens a box in place, and Save plan writes the next revision as you. A save that changes nothing writes nothing. If the plan changed since you opened the box, nothing is saved: the page says "The plan changed since you opened it; revision N is shown. Saving again replaces it.", shows that revision above what you typed, and keeps your text, so you can merge and save again. Plans work with the workflow off too.

A save sends the whole text and the revision it was based on, as ticket edits send their version. If someone saved in between, the save is refused with the plan as it is now, so no revision is lost: read it, merge, and save again. A ticket's history and the activity page record each new revision by number, never the text.

## Decisions

A decision is a question parked for the owner, a ruling an agent made, or an approval. Agents ask them as they work, with the options and their trade-offs, a recommendation, and why it matters; the owner answers in conversation with the agent, in [the inbox](/help/inbox), or with `vaquero decision answer` (see [the command line](/help/cli)). The API's [decisions](/help/api#decisions) and the `ask_decision`, `answer_decision`, `go_decision`, `withdraw_decision` and `list_decisions` tools do the same.

- **Questions** wait for the owner. Only the owner answers one; an agent never answers a question, its own or another's.
- **Rulings** are calls an agent made and recorded as its own, already answered. The owner can overrule one; the history keeps the answer it replaced. A ruling recorded with basis `found` is a decision made earlier that an agent found, in a document, a ticket or a commit, with its source; it lists as decided on [the trail](/help/briefs#the-trail).
- **Assumptions** are questions asked with basis `assumed`: a choice an agent made without anyone deciding it, with where it was written if anywhere. One has a single option, Confirm; the owner confirms it or changes it in words, and only the owner answers it. An assumption never waits in the inbox or counts in the sidebar, holds no ticket back and has no step to move on; it is listed on the trail until it is answered.
- **Approvals** are of a plan, a merge or a release. Merges and releases always need one. Only the option labelled Approve approves, so every approval has one, and typed text that reads Approve is refused ("Choose Approve."); the [runs](/help/runs) article says what a merge and a release approval pin; an approval with no options offers Approve and Request changes.

When the owner answers in conversation, the agent records the answer as relayed, quoting the owner's words; an answer given without an agent, in the command line or the API, is direct. Through MCP every answer is relayed, so run `vaquero mcp` with `--agent NAME`. Both count the same, and each decision shows which it was. Until Vaquero has sign-in, every agent on this machine uses your token, so this rests on trust.

Asking for a plan approval notes, for each ticket, its requirement, its plan revision, its epic, and the sub-tickets it covers (its sub-tickets, theirs and so on, except any with a plan of its own and what is under it) with their requirements, as they stand. If any of that changes before the answer (a sub-ticket added, removed or edited, or the ticket moved to another epic), Approve is refused ("The plan or requirement for VAQ-12 changed since this was asked; ask again."), so an approval always approves what you were shown; Request changes is still taken. `vaquero decision show` and the API's decision list, under "Approving covers" and `asked`, what an Approve covers: each ticket's plan revision, its epic and its sub-tickets. Approving a plan, with Approve, records for each of the decision's tickets the requirement as approved, a hash of the ticket's title and description, the revision of the ticket's own plan (none, for a sub-ticket without one: it relies on its epic's own approval), and the sub-tickets it covers as you were asked about them. One approval can cover several tickets. Any other answer records no approval.

A plan approval also pins the ticket's files: every [reference](/help/repositories) to a repo path, at the main branch's current commit, with the file's content then. URL references aren't pinned. Asking is refused when a referenced file isn't on main ("docs/x.md isn't on main; merge it before asking for approval."), or when the repository can't be read. If a pinned file's content changes on main before the answer, or the ticket gains or loses a repo-path reference, Approve is refused ("A file VAQ-12 references changed since this was asked; ask again."); a commit that leaves the file's content as it was changes nothing.

An approval answered Approve with `held` true isn't a go yet: the owner has recorded the answer but not released the step, so wait until `held` is false (the owner's Go) before building, merging or releasing.

An answered approval is final. To take one back, ask for a new plan approval and answer it Request changes: the latest answered plan approval of a ticket is the one that counts. Editing the ticket's requirement or plan also leaves the approval behind.

## Readiness

With the workflow on, a ticket is ready when it is a todo the board calls ready (unassigned and unclaimed, nothing open blocking it or its epics, no open sub-tickets; see [the ready queue](/help/agents-and-claims#the-ready-queue)) and its plan is approved. The tier doesn't gate it: a ticket with none counts as standard.

A ticket's approval is its own when it has a plan, or when a plan approval naming it was answered. Otherwise it is the approval of its nearest epic that has a plan or an answered plan approval of its own, which covers the sub-tickets, and theirs, that the epic had when it was asked, each as it was then; a sub-ticket with a plan of its own isn't covered and needs its own approval. So approving an epic with no plan covers its sub-tickets, and theirs, just as approving one with a plan does. A cancelled epic covers nothing; a done one still does. A sub-ticket with repo-path references of its own needs its own approval too.

An approval goes stale when anything it covered changes: the title or description, the plan, a referenced file on main, the ticket's epic, or a covered sub-ticket. An epic's own approval goes stale too when a sub-ticket it covered changes its title, description or epic (detached, or moved under another ticket): the epic reads "Changed since approval: VAQ-13's description. Ask again." or "Changed since approval: VAQ-13's parent. Ask again.", naming the first. A sub-ticket done, cancelled or moved to another project since doesn't count, and one added since isn't covered: it asks for its own approval, and the epic stays as it was. The other sub-tickets stay as they were too: each is read by its own approval and the tickets between it and its epic. Moving a ticket to another project clears its approvals, so it needs approving again there, and again if it comes back.

A ticket that isn't ready says why, as what to do:

- Ask for plan approval.
- Changed since approval: {what}. Ask again.
- Its epic changed since approval: {what}. Ask again.
- Can't check its files: {why}.
- Approved, on hold. Press Go. You answered the approval and held it; press Go in the inbox or on the ticket page, or run `vaquero decision go ID`. A held approval that went stale reads as changed since approval instead.

{what} is the description, the plan, its parent, or a file's path; {why} is that git isn't installed, git 2.31 or later is needed, git's version couldn't be read, no repository is set, the repository settings changed since approval, or the repository can't be read. A ticket whose files can't be checked is never ready; when that is because the repository settings changed, asking again pins the files from the repository as it is set now.

The ticket page shows a todo's readiness in its side panel: Ready, or the one reason. Where the reason is to ask for approval, or to ask again, an Ask for approval button asks a plan approval of the ticket (or of its epic, when that is where to ask); the open approval then shows on the page, with every other open decision naming the ticket, as the inbox's cards under Decisions: a button for each option and a note, and the owner answers there. The readiness block keeps Ready or its reason, Ask for approval and Ask again. A ticket's own open plan approval shows whatever its status. When the ticket or anything the approval covers changes while it waits, Approve is refused; Ask again withdraws the waiting approval and asks a new one about the ticket as it is now. Every open question and approval, across projects, also waits in [the inbox](/help/inbox), where one click answers it directly, with an optional note; a refused answer stays on its card with the reason.

The ready queue (`vaquero ready`, `GET /api/v1/ready`, the `ready_tickets` tool) and the board's ready mark leave out a ticket that isn't ready. Every ticket in the API answer, and the summary of a todo ticket in a list, carries `readiness`: `ready`, the `reasons` (one at most, none for a ticket that isn't a todo), `action` (`ask`, `ask_again` or `go`), `epic` (the key of the epic to ask on, when the approval to ask for is the epic's) and, with `go`, `decision_id` (the held approval). The on hold reason counts only until you press Go. When the ticket has repo files, `readiness` also has `files`: each file's `path` as pinned and its `state`: `unchanged`, `changed`, `renamed` (with `now`, its path on main), `gone` (no longer on main, or no longer referenced), `added` (referenced, but not pinned by the approval) or `unchecked`. `vaquero ticket show` lists them under Files. Opened from the ticket's reference, the file view says when a file changed since the approval, with Show changes, was renamed or removed, or can't be checked.

The needs-a-plan queue is the other side of the ready queue: `vaquero ready KEY --plan`, `GET /api/v1/ready?work=plan` or `ready_tickets` with `work` set to `plan` lists the tickets to plan, oldest change first. A todo whose reason is "Ask for plan approval." or a changed-since-approval one puts a ticket on it: the epic when the reason names one, else the ticket, once however many todos name it. "Can't check its files" and an approval on hold are never planning work. The ticket to plan must be unassigned and unclaimed, not done or cancelled, and have no open plan approval and no open question naming it. Planning takes no claim. The `plan` prompt takes its ticket from this list when you give it none.

With the workflow off, tickets carry no `readiness`, and ready means what the board's rule says.

## Audits

An audit record says that a kind of audit (QA, hygiene, continuity or docs) ran on a project: when, who recorded it, the commit it looked at, a short note and the tickets it filed. Any actor records one, the owner or an agent, with the workflow on or off, through `vaquero audit record`, the `record_audit` tool or `POST /api/v1/projects/{key}/audits`. The audit prompt records one when it finishes a run.

A record gates nothing. `vaquero audits KEY` (or `list_audits`) says for each kind when it last ran, the days since and the runs merged since. Whether an audit is due is not decided here: the cadence lives in the project's [workflow settings](#workflow-settings) in the repository. A record shows in the project's history, under the Runs and audits kind, and on each ticket it filed.

## Workflow prompts

Vaquero ships the workflow as prompts: instructions an agent follows for a longer job, filled in with the ticket or project it is about. They name only the tools and commands Vaquero has, and anything for you to decide comes to you as a [decision](#decisions), never left in the chat.

| Prompt | Arguments | What it does |
|---|---|---|
| `plan` | `ticket` (optional: with none, the first ticket `ready_tickets` lists with `work: "plan"`) | Writes the ticket's plan and asks you to approve it, without building anything. It then waits for your answer with `vaquero wait` (or the MCP `wait` tool): on Request changes it revises the plan and asks again; on Approve, or Approve held, it reports and stops. When Vaquero warns that another live [session](/help/agents-and-claims#agent-sessions) shares its branch or worktree, it first asks you in the terminal whether to continue or stop |
| `work` | `ticket` (optional: with none, the first ticket `ready_tickets` lists) | Builds a ready ticket, or an epic and its sub-tickets, from its approved plan: it claims it, makes a new worktree on a branch of its own from main (named by the Branches section of the project's [workflow settings](#workflow-settings)), builds test-first, runs the project's gate and a review, and records its progress in the ticket's [work log](/help/agents-and-claims#the-work-log), resuming from it when the ticket is already in progress, or in review after you asked for changes. It works the ticket as a [run](/help/runs) named after it (an epic's sub-tickets join the run as they start), so Vaquero moves the tickets: In progress as they join, In review when the merge is asked, Done once the merged commit is in main. It asks you to approve the run's merge (an approval of subject merge on the run, which pins the branch's head; the question names the branch, its head and its commit count) and waits; only on Approve, not on hold, does it merge, locally in the main checkout, in the style the Merge section of the workflow settings names (`git merge --no-ff` or `--ff-only`), and it never pushes or tags (the one push is the run's own branch, before the merge approval, when the Merge section names a CI workflow: it runs that workflow on the branch with `gh` and asks for the merge only once it passed, naming the CI run); a merge that stops on conflicts is aborted and reported, never resolved there. While it waits on you it renews its claims, so another session never takes the ticket meanwhile. Choices it can make itself are rulings, yours are questions, and anything destructive is always a question. It stops on a ticket that isn't ready (planning is the `plan` prompt's job), waits on one approved and on hold, and never takes a branch or worktree another live [session](/help/agents-and-claims#agent-sessions) holds |
| `triage` | `project` | Sorts the project's open tickets onto tracks and records its small changes as rulings you can overrule: a track among the backlog statuses, a link between overlapping tickets, a missing tier, a draft of acceptance criteria for a ticket nobody has started. Everything with consequences it asks as one question, with the options Do all and Do none: moving a ticket to Todo, a priority, cancelling a duplicate, moving merged work to Done, merging tags. It also asks, as a question of its own, whether to run each audit that the [workflow settings](#workflow-settings) say is due. It never runs an audit, never answers for you and never edits code |
| `audit` | `project`, `kind` (`qa`, `hygiene`, `continuity` or `docs`) | Runs one kind of audit over the project and, once you say yes, files each finding as its own Backlog ticket tagged `audit-KIND`, without fixing anything; the docs audit corrects the documentation itself and files only what it can't fix |
| `intake` | `project` | Brings a project into Vaquero: reads its repository, its documents and its tickets, writes its [brief](/help/briefs), records the decisions it can cite as found and the choices with no recorded reason as assumed, and ends with one question, "Where next?", for you to answer. It changes nothing in an existing project's repository or tickets and files no tickets. For an empty project it drafts the brief from your first sentence of direction and offers a first handful of tickets, filing only those your answer names. It needs no workflow settings |

Triage changes only what is small and easy to undo, and records each change as a [ruling](#decisions) on its ticket, so you can overrule it in the inbox and it doesn't make that kind of change to that ticket again. It asks about everything else in one question for the whole pass: a move to Todo, a priority, a cancellation, merged work left In review, two tags to merge. Answer Do all, Do none, or in words naming the numbers. A pass makes at most 20 changes and asks at most 20 proposals.

To start one in Claude Code, with Vaquero connected as an MCP server called `vaquero` (see [MCP](/help/mcp#connecting-a-client)), type its slash command, such as `/mcp__vaquero__plan VAQ-12`, `/mcp__vaquero__work VAQ-12`, `/mcp__vaquero__triage VAQ`, `/mcp__vaquero__audit VAQ qa` or `/mcp__vaquero__intake VAQ`. Any other MCP client lists them as the server's prompts. Without MCP prompts, print the same text and hand it to the agent:

    vaquero workflow plan --ticket VAQ-12
    vaquero workflow work --ticket VAQ-12
    vaquero workflow triage --project VAQ
    vaquero workflow audit --project VAQ --kind qa
    vaquero workflow intake --project VAQ

`vaquero workflow` lists the prompts, and needs no server. An audit follows the project's audit pack for its kind, kept in the project's repository at `.vaquero/audits/KIND.md` (or `.claude/agent-workflow/audits/KIND.md`); without one it stops and says how to start one. `vaquero workflow pack KIND` prints Vaquero's template, with its headings to fill in:

    vaquero workflow pack hygiene > .vaquero/audits/hygiene.md

## Intake

Intake is how a project comes in, by the `intake` prompt. For a project that already has a repository, tickets or a brief, it reads them and changes nothing: it never edits, commits or pushes, never runs the project's build or tests, and never moves, edits or files a ticket. What it writes goes into Vaquero:

- the [brief](/help/briefs): what the project is, for whom, how it is built and tested (each command with the file it comes from) and its architecture as it stands, with the documents it read linked where they are and what it noticed listed. A brief you already have is yours: intake leaves it, and when what it found differs it asks whether to revise it, unless you asked for a revision when you started it;
- the [trail](/help/briefs#the-trail): a decision it can cite, from a document, a ticket or a commit, as a found ruling naming its source, and a choice nobody recorded a reason for as an assumption, at most ten of each, the ones that matter most;
- one question, "Where next?", with three or four directions the reading suggests, each with its trade-off, and room for your own in words. One of them is always a health check: the qa, hygiene, continuity and docs audits, through the `audit` prompt.

Where the project stopped is the project's own, on its page and from `vaquero stopped KEY`. With no repository set, or one the server can't read, intake reads the tickets and the documents they link and says what it couldn't see. Whatever you answer is later work, through the other prompts.

A project with no tickets, no brief and no repository (or an empty one) is new. There your first sentence of direction is the intake: give it with the prompt, or intake asks for it in the terminal, and it interviews you only when you ask it to. It drafts the brief from that sentence (what it is, for whom, its constraints and its first architectural choices, each with a line of reasoning), records every line you didn't say as an assumption, and asks "Where next?" with a first handful of tickets, numbered, and three or four directions through them. It waits for your answer, then does exactly what it says: it files the tickets your answer names, in the project's first backlog status, each with acceptance criteria, and sets up a repository only when your answer says to, and only what it says (where, and with what). It never adds a remote or pushes, and gives you the `vaquero project edit KEY --repo PATH` line to run, since the repository setting is yours. It fills in [workflow settings](#workflow-settings) only when you say to, and then only the values you gave, leaving the rest for you.

## Workflow settings

The workflow prompts take a repository's own rules from one file, `.vaquero/workflow.md` at its root, beside the audit packs: the gate to pass, the branch names, the commit subject, how to merge, what waits for your yes and how often each audit is due. When the file is missing, `vaquero connect` proposes one read from the repository (its Makefile or `package.json`, its branch names and main's commit subjects) and writes it when you say yes, or with `--yes`; see [the command line](/help/cli). `vaquero workflow settings` prints the template:

    vaquero workflow settings > .vaquero/workflow.md

`vaquero workflow settings --check` (or `--check FILE`) reads the file you wrote and lists each problem with its line, exit 0 when it is readable; run it before you commit, or in CI. Fill it in and commit it. Every prompt but `intake` reads it from main, through Vaquero (as `read_file` does), when it starts. Text before the first section is context, and so is a `###` heading inside one. A section still holding a placeholder in angle brackets is unfilled. The six sections, found by their exact headings:

| Section | What it holds |
|---|---|
| Gate | One fenced code block with the one command that must pass before a merge. Prose after it is notes, quoted to whoever runs the gate |
| Branches | Two list items, `- Ticket:` and `- Epic:`, each a pattern in backticks. `{key}` is the project key in lower case, `{number}` the ticket's number, `{slug}` a few words of its title joined by hyphens, and `{run}` the run's name. A ticket's pattern needs `{number}` |
| Commits | `- Subject:` with `{Area}`, `{summary}` and `{ticket}`. It must hold `({ticket})`, because a ticket's commits are found by its key in parentheses. Further list items are trailers, each `Name: value`, written as they stand |
| Merge | One word: `merge` (a merge commit) or `fast-forward`. Squash and rebase are refused: Vaquero records a run's merge only when its approved head reaches main. An optional item, `- CI: ci.yml`, names a GitHub Actions workflow: the `work` prompt pushes the run's branch, runs it there and asks for the merge only once it passed |
| Hard stops | A list of actions, in your words, that wait for your yes, or the word `none`. Anything destructive, and changing a document the work answers to, always wait, so they aren't listed |
| Audits | A table with the header `\| Audit \| Merged runs \| Days \|` and a row for each kind, `qa`, `hygiene`, `continuity` and `docs`: an audit is due every so many merged runs or days, whichever comes first. Each is a whole number from 0 to 1000; 0 turns that part off, and both 0 turns the kind off |

Each prompt reads only the sections it uses: `plan` the Gate (its plan's verification quotes it); `work` the Gate, Branches, Commits, Merge and Hard stops; `audit` the Hard stops, and the Commits for the docs audit's commit; `triage` the Hard stops and Audits; `intake` none, since a project being brought in often has no settings yet. So a project with its Audits section unfilled can still plan and work. A prompt never guesses: it stops, changing nothing, when the project has no repository, when the file isn't on main, when a section it uses is missing or unfilled ("The workflow settings' Gate section is missing or unfilled: fill it in .vaquero/workflow.md and commit it."), or when a value is outside the format ("The workflow settings' Merge section can't be read: squash isn't allowed: …"). It doesn't fall back to any other file or a value it remembers.

A repository with a `.claude/agent-workflow/profile.json` moves its settings here; that file isn't read. Its keys map to these sections:

| Profile key | Section |
|---|---|
| `gate.command` | Gate |
| `repo.branchPattern` | Branches |
| `repo.commitFormat` | Commits |
| `repo.mergeStyle` | Merge |
| `hardStops` | Hard stops |
