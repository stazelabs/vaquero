# Vaquero design, revised (2026-12-01)

Status: approved by the owner on 2026-12-02 (VAQ-341). The authority on what Vaquero is and where it goes.

This document replaces `2026-11-18-vaquero-design.md` and `2026-11-26-direction-reset.md` as the one description of what Vaquero is and where it goes. Feature specs stay as records of how each part was built; where one disagrees with this document, this wins. It comes from a step-back review with the owner on 2026-12-01, after 13 days, 881 commits and 15 releases.

## Intent

Vaquero is a shared space where people decide what to build and track it without colliding. People decide; it is all in one place; agents go off, do the work unattended, and report back with status and findings; then again.

A single developer, local first, is table stakes. A small team comes next, on one member's machine through a tunnel or on a minimal host. A project arrives in Vaquero either new, shepherded into place, or existing: imported, its current state written down, and a forward plan laid out for people to decide on.

It is less about agents running all the time and more about a surface where people together orchestrate requirements and specs, design (code and visual), and the work itself.

## What the review found

Kept, because they held under everything built on them:

- `internal/core` as the only writer, one event per change, one API behind the web, the CLI and MCP.
- Decisions as records: questions and approvals with options, answered in one inbox, relayed or direct.
- Work lives in the store, not in a session: plans, the work log and claims make any session resumable.
- Git read with a security model, and state derived from facts instead of advanced by hand.
- Upgrades that never lose data: a fixture per release, a snapshot before every risky change.

Learned:

1. **The procedure was in the wrong place.** The `work` prompt is a 154-line state machine in prose (lease lengths, exit codes, retry counts). An agent interprets it and Vaquero checks facts afterwards. Each line is a scar from a failure.
2. **Locks where checkpoints would do.** Pins, staleness, frozen runs and holds guard against an agent that holds the owner's token and the owner's git. Their real value is the checkpoint and the record. The readiness rule was rewritten three times and regrew its exceptions each time.
3. **Watching was built before reporting.** Sessions, the Now panel, side by side and the wall serve "watch the agent beside me". What comes back from an unattended run is still scattered over a work log, a merge card and comments.
4. **Only one project ever used it.** The reset put a second project before knowledge features and hosted mode. Both of those started; the second project did not. The workflow is tuned to Vaquero's own repo and one harness.
5. **Rulings became case law.** About 860 references to ruling ids across 24 series, and several specs that amend each other. No one document said what the system is.
6. **Too many ideas.** Near 30 concepts against a goal of a handful.
7. **Nothing brings a project in.** `connect` wires a repo and `import linear` reads a CSV of issues. Nothing surveys an existing project and proposes where it goes next.

## Goals

- One place for a project's tickets, decisions, working documents and reports, shared by people and agents, where no two of them overwrite each other.
- A project comes in cleanly: new, from an existing repository, or from an existing tracker, and ends intake with a brief, where it stopped, and one question to decide: where next.
- The loop is short and predictable: decide, hand out, work unattended, report, review. Two touches by a person per ticket, one for small work.
- It works on any repository without editing a prompt, and on a second harness.
- A small team shares one instance. Every member can decide.
- It stays one binary and one file, and data survives every upgrade.

## Non-goals

- Supervising agents live, or running them all the time. Vaquero hands work out and takes reports in.
- Roles, permissions per project, or approval chains. Every member can decide; finer rules wait until a team asks for them.
- Sync between instances. Data moves by export and import.
- Calling model APIs. Work runs in the members' own coding-agent harnesses.
- Pull requests, checks and reviews from a forge; test management; architecture as a feature of its own (a project's first architectural choices are a part of its brief). Each waits for the loop and the team to be solid.
- Telemetry, release checks, or any network use that was not configured.

## Anti-goals

Vaquero has failed, even if it works, when:

- an upgrade loses data or needs manual steps;
- two people, or a person and an agent, silently overwrite each other;
- a person cannot predict from the page whether work will start or a merge will go ahead;
- a new user must learn a concept beyond project, ticket, status and decision before their first ticket;
- a prompt holds a step a command could have done;
- bringing a second project in means editing Vaquero's prompts or code.

## Principles

Vaquero herds the chaos. It assists agentic coding without getting in its way. Every design and every feature is weighed against the seven promises below; the rules after them say how we build.

### What Vaquero promises

1. **A person always decides.** This one does not move. A person can hand some decisions to agents; handing one over is itself a decision: explicit, scoped, recorded and revocable. Every call an agent made under it comes back in the report, and the page always shows what will happen next. Where the useful threshold sits is found by experiment (see Open).
2. **As much embrace as asked for.** Structure comes in degrees and starts out of the way. A toy never pays for a product's process, and stepping up later never means starting over.
3. **Into the breach with a default.** There is always an opinionated answer on offer (a brief, settings, a next step). Nobody faces a blank page, and nobody is made to fill in a form.
4. **Every project knows what it is, how it got here and what was next.** Its drivers and first-pass direction are written down at whatever length suits: three lines for a toy. Vaquero can draft them from the conversation or the repository, before the first code or after it. The path of decisions, including the ones nobody made, can be read in one place, and a project picked up after months says where it stopped.
5. **Meet the project where it is.** New, existing or mid-life, Vaquero adapts to the repository, tracker and documents it finds. Nothing brought in is lost.
6. **The whole life, on purpose.** Starting a project, bringing one in and keeping one going are each mapped. Every activity on the map is either supported or named as out; none is covered by accident.
7. **One record, no collisions.** Decisions, work and reports live in one place and survive any session.

The test for a feature: where does a person decide here, and what happens when they don't care?

### How we build it

1. **Mechanics are commands; judgment is prompts.** Anything with one right answer (branch names, worktrees, leases, waiting, merging as approved) is code with tests. A prompt holds what to build, how to review it and what to ask. The `work` prompt fits in about 50 lines.
2. **Approvals are checkpoints.** An approval records that a person saw this and said yes. A later change is shown, with what changed. Only two things refuse: work starting on a ticket that is not approved, and a merge at a head other than the approved one. Where a checkpoint is handed to agents (section 3) the approval is still written, by the agent, marked as its call under that setting; the two checks are never skipped.
3. **A report is the unit that comes back.** One readable record per run.
4. **People, not "the owner".** Rules name "a person, directly" (a signed-in member, or the local user). A team of one is the same rules with one member.
5. **A concept budget.** Day one: project, ticket, status, decision. Plans, runs and reports appear once a project has work going through the loop. The brief is a document, the trail and where it stopped are pages, and who is asked is a setting; none is a noun to learn first.
6. **One living design.** This document is edited in place when the design changes. A ruling is folded into it and into a named test, and its id retired.
7. **Prove before widening.** No new surface until two projects other than Vaquero run the loop.

## Design

### 1. The shared record

What Vaquero holds, and how it stays conflict-free:

| Record | Conflict rule |
|---|---|
| Tickets, sub-tickets, statuses, tags, links, comments | A save names the version it read; a stale save is refused and the draft kept (as now). |
| Decisions | The first answer stands; a second person answering sees it answered, with by whom. |
| Documents (below) | Versioned, every revision kept, stale saves refused (as plans now). |
| Claims | One live claim per ticket (as now), renewed by use (section 3). |
| Reports | Written once by the run that made them; appended, never edited. |

**Documents.** Plans generalize to documents: a kind (`brief`, `plan`, `spec`, `design`), attached to a project or a ticket, with revisions and a diff between them. A project has one `brief`; it is the only kind every project has, and "brief" in this document always means it. Working documents live in Vaquero so that people and agents never contend over a file on a branch. When a spec is settled, an agent commits it to the repository in a run like any other change, and the document links the committed file. A `design` document holds images and links beside its text; that is all visual design gets in this revision.

**The trail.** One page per project, in order of time, reading from the project's records: direction given, revisions of the brief, and every decision. Each entry is one of three kinds, and the page can show any one alone:

- decided by a person;
- called by an agent, under a checkpoint handed to it (section 3), with what it turned down;
- assumed: written into the brief or a plan without anyone deciding. An assumption stays listed until a person confirms or changes it.

All three are decision records. An agent's call is one answered by the agent, marked as its call and naming the setting it acted under; a person can reopen it. An assumption is one nobody was asked and nobody answered, with where it was written; confirming or changing it answers it, so it keeps its identity across revisions of the brief. A decision that intake found is one marked decided, with the document, ticket or commit it was found in. An agent still never answers a question that was asked of a person; it relays a named member's words (section 5).

**Where it stopped.** Shown at the top of a project that has been idle, and printed by one command for an agent resuming it: what was in progress and its last log entry, what was next, what is unanswered, and any branch not merged. It is read from facts, so it is right even when a session died mid-task. The one thing written for it is a "next" line an agent keeps current while it works, beside its doing line; intent is recorded before a stop, never asked for after one.

### 2. Intake

One prompt, `intake`, and the commands under it. It ends with documents and tickets for people to decide on; it never starts work.

- **A new project.** The first sentence of direction is the intake; there is an interview only when a person wants one. From it an agent drafts the brief (what it is, for whom, constraints, and first architectural choices with a line of reasoning each), marks whatever the person did not say as assumed, sets up a repository that can be run and tested, fills in the workflow settings from what was chosen, and files a first handful of tickets. Whether the brief is asked about before work starts follows who is asked (section 3). When direction changes the brief is revised and its revisions kept.
- **An existing project.** Intake reads the repository, its documents and its tickets, changes nothing in any of them, and ends by asking where to go next. What a person sees at the end:
  - a brief written back from what was found: what the project is, for whom, how it is built and tested, and its architecture as it stands;
  - the trail, rebuilt as far as the sources allow: a decision found in a document, a ticket or a commit is listed as decided, with where it was found; a choice with no recorded reason is listed as assumed;
  - where it stopped, in the same shape as for any idle project (section 1): finished, half done, broken, unknown;
  - one decision, "Where next?", with the few directions the reading suggests and room for the person's own.
  
  Documents stay where they are and are linked, not copied. Intake files no tickets of its own: what it noticed is listed in the brief, and the answer to "Where next?" decides what becomes work. A health check with the audit packs is one of the directions on offer, not a step of intake.
- **An existing tracker.** `vaquero import linear` grows from the issue CSV to the whole project: comments, sub-issues as sub-tickets, relations as links, assignees, attachments, and each issue's original address kept as a reference. Keys and numbers are kept (as now), so branches and commits still resolve.
  - **See how it looks.** `--dry-run` prints what would be made, by status and by what could not be carried. A real import lands in its own project, which can be looked over on the board and deleted (a snapshot is taken first, as for any delete).
  - **The handover.** After import the old tracker is the archive and Vaquero is where changes go. Intake's triage pass then places the imported tickets on tracks and asks, as one decision, which to carry forward.
  - The importer reads the tracker's API from the CLI, with a key given to that one command. It is the only network use in intake, and it happens only when that command is run.
- **Workflow settings without hand-tuning.** `vaquero connect` proposes the gate, branch pattern and commit subject from the repository (its Makefile or package scripts, its recent branches and commits) for a person to confirm.

### 3. The loop

**Decide.** A person approves a ticket: its description and criteria, with its plan when it has one. A small ticket can be approved as written, with no plan. An epic's approval covers its sub-tickets.

**Hand out.** `ready` lists todo tickets that are approved and have nothing blocking them. That is the whole rule. A changed description or plan after approval reads "Changed since approval: {what}" and waits for a person, as now. Changes to referenced repository files and to an epic's descendants are notices on the page and in the report, not refusals.

**Work unattended.** Two commands carry the mechanics, run by the agent in its own shell as the member who started it:

- `vaquero work start TICKET` reads the workflow settings, checks the ticket is ready, makes the run, the branch and the worktree, claims the ticket, and prints what was approved. It refuses, with one sentence, when anything is in the way.
- `vaquero work finish` runs the gate, pushes the branch and waits for CI when the settings name it, writes the report, asks for the merge, and waits for the answer. On Approve at the same head it merges as the settings say and cleans up.

The server still never writes to a repository. The CLI doing so, for the member, in the member's clone, replaces the invariant "Git only through `internal/gitread`": the server's git stays there, read-only, and the CLI's writes get their own package and security model.

A claim is renewed by use: a long lease that any command or tool call from the run renews. There is no lease arithmetic in a prompt and no process to keep alive. A run that goes quiet lets its claim lapse, as now.

**Report back.** Each run writes one report: what was asked, what was done, what was not and why, each criterion with its evidence, findings filed as tickets, rulings made, questions still open, the branch head and the CI run. The merge ask shows the report. The inbox lists reports to read beside decisions to make.

**Review.** A person answers the merge ask. Approve merges at that head. Request changes sends the notes back to the same run. Reading the report is the review; a person who wants the diff has the branch.

**Sizes.** The same loop at three weights, set by what was approved:

| Size | Approval before work | Approval after |
|---|---|---|
| Small | The ticket as written | The merge |
| Standard | The plan | The merge |
| Epic | The epic's plan, covering its sub-tickets | One merge for the run |

A person can also approve a small ticket to merge when its gate and CI pass, with no second touch. The report still arrives.

**Who is asked.** How much of the loop comes to a person is a project setting, not a different loop. There are five checkpoints; the setting says which ones a person keeps.

| Checkpoint | Hands-off end | Middle | Curated end |
|---|---|---|---|
| Direction ("build X", "now make it do Y") | Person | Person | Person |
| Brief and spec | Agent writes, no ask | Agent drafts, a person may edit | Agent drafts, a person approves |
| Plan and tickets into the queue | Agent | Agent; a person for big work | A person approves each |
| Merge | Agent, on green | Agent on green for small work; a person for the rest | Person |
| Release, and anything hard to undo outside the repository | Person | Person | Person |

- The record is the same at every setting: the brief, the tickets and the report are written either way. Only the asking changes, so stepping up means asking at more checkpoints, with nothing to reconstruct.
- Each checkpoint handed to agents is a standing decision. A named setting is a bundle of them; a person can also move one at a time. This replaces the workflow's on and off. Each row is a setting with a fixed list of values that commands read (a person, an agent, an agent for small work); it is never free text for an agent to interpret. Finer rules, such as section 4's example for dependencies, wait for the experiment (see Open).
- The brief is asked about as a decision where its row says so, and the agent waits for the answer. That is the prompt's doing; an unapproved brief is not a third refusal.
- The first and last rows never move.
- **Small is a person's word.** A ticket with no size always asks. Only a person marks a ticket small, directly or through a rule a person wrote ("a patch update is small"). An agent may propose a size and never sets one, so it cannot route itself past the merge ask.
- **Where a project starts.** Creating a project asks once which setting it wants, with the middle one chosen unless the person picks another; it is the one question asked up front, because it sets how many come later. A project that had the workflow on moves to the curated end and behaves as before. One that had it off moves to the hands-off end, so nothing new is asked or refused.
- At the hands-off end an agent that meets a real fork picks, keeps going, and puts the call and what it turned down at the top of the report. It does not stop to ask.
- Vaquero does not nag. Whether it ever interjects ("are you sure?") at some threshold is left open until real use shows where one would help (see Open).

### 4. Upkeep

Keeping a project going is mapped, so that nothing is covered by accident. Finding problems was never the hard part; what is found lingers. So each row has a way to find and a way to stop it lingering.

| Area | Finding | Not lingering | State |
|---|---|---|---|
| Dependencies | A `dependencies` audit pack: outdated, vulnerable, unmaintained | A standing decision, for example "patch and minor updates merge on green; a major one asks" | New |
| Tech debt | The `hygiene` pack | Each item shows its age; old ones are asked about together, once: work them, keep them or drop them with a reason | Pack exists; the aging and the one question are new |
| Documentation | The `docs` pack | Every report says which documents its change touched and which it left behind | Pack exists; the report line is new |
| The running product | The `qa` and `continuity` packs | Findings are tickets, as now | Exists |
| The queue | The `triage` prompt | As now | Exists |
| Direction | "Where next?" (section 2), asked again when the queue runs dry | The answer becomes the next work | New |
| The brief and the trail | Revised by the work itself | Assumptions stay listed until confirmed | New |
| Reports from outside the team, release notes, checks after a release | | | Out, until a project asks |

- Vaquero starts no agent, so nothing here runs by itself. A person, or a schedule in their own harness, starts an audit. Vaquero shows what is due as one quiet line (on the project and in where it stopped), never as a prompt to act.
- A project sets which rows it wants. A throwaway sets none, and none is shown as due.
- Upkeep is small, frequent and easy to check, so it is where handing checkpoints to agents is tried first (see Open).

### 5. The team

- **Members.** An instance has members. Any member can invite another; each signs in with a password (passkeys later). Local mode is one implicit member and no sign-in, as now.
- **Deciding.** Every member can answer any decision, approve any ticket or merge, and change any project's settings. Each act records who did it.
- **Agents act for a member.** A token belongs to a member; an agent using it is that member's agent. An agent never answers a question asked of a person; it relays a named member's words, as now. Its own calls under a checkpoint handed to it are recorded as its own (section 1).
- **What stays on the machine.** Setting the first password and anything that reads the server's own disk stay with whoever runs the server.
- **Hosting.** The same binary: on a member's machine behind a tunnel, or on a small host. Nothing else to run.
- **Git on a team.** Each member's agents work in that member's clone, and a hosted server may have no clone at all. So git facts (branch head, commits past main, CI result, merged or not) are reported by `work start` and `work finish`, and the server's own reads are an enrichment for when it has a clone. This is the 2026-11-18 design's starting position, and it is why section 3 needs few git-derived refusals. The approved-head check and "on green" rest on what the CLI reports, which is accepted: the CLI acts for a member who could merge by hand. When the server has a clone, its own reading wins. Where it stopped shows the last reported facts with their time.

## What happens to what exists

| Part | Verdict |
|---|---|
| Core, events, the API, the CLI and MCP on it | Keep |
| Tickets, board, list, search, editor, attachments | Keep |
| Decisions and the inbox | Keep; the centre of the product |
| Plans | Keep; generalize to documents |
| Work log | Keep; the report is built from it |
| Acceptance criteria and evidence | Keep; shown in the report |
| Claims | Simplify: renewed by use, no leases in prompts |
| Readiness | Simplify: approved, unchanged text; the rest become notices |
| Runs | Simplify: a name, a branch, its tickets, its report, its merge approval |
| Hold and Go | Drop: an answer takes its step when given; not answering yet does the same job |
| Tiers and the tier map | Keep the field; no new work |
| `plan`, `triage`, `audit` prompts and packs | Keep; shorten against "mechanics are commands"; add a `dependencies` pack |
| The workflow's on and off | Replace with who is asked (section 3) |
| `work` prompt | Rewrite on `work start` and `work finish` |
| Workflow settings file | Keep; proposed by `connect` |
| Linear CSV import | Grow into the tracker import of section 2 |
| Sessions, Now, side by side, the wall, Work this | Demote: kept working, no new work |
| Hosted mode, one owner | Keep; becomes the base for members |
| Requirement kinds, architecture as its own feature, test management, the view from the code | Park |
| LLM assists, forge integration, roles | Drop from the design |

## Order of work

1. **Steady.** Clear the open review tickets (the renderer crash first). No new surface.
2. **Intake.** The tracker import with a dry run, the reading of an existing project that ends in "Where next?", the brief (documents as far as that one kind needs), the trail and where it stopped, `connect` proposing settings. Use it to bring OZA in and look at it.
3. **The loop's mechanics.** `work start`, `work finish`, claims renewed by use, the report, the shorter prompts, and who is asked as a setting. Driven by what OZA's first week shows.
4. **A second project.** The stazelabs website: a different gate and many small changes, so the small size is tested for real. It and OZA run at different settings of who is asked, and upkeep on both is where handed-over checkpoints are first tried: the `dependencies` pack, debt's age and its one question, the report's line on documents.
5. **The team.** Members and invitations, on hosted mode as it stands.
6. **Documents.** Specs and design documents drafted in Vaquero.

Steps 2 to 4 are the proving that "prove before widening" asks for, so the pages they add are not held back by it.

## Measures

- A repository new to Vaquero reaches its first merged ticket within an hour, with no prompt or code edited.
- The `work` prompt is at most 50 lines.
- Touches by a person per ticket: two, or one for small work approved to merge on green.
- A new user's first ticket needs four nouns.
- Each of these is read from events; nothing is sampled or stored for it.

## Open

One thing is left open on purpose, to be settled by use and not on paper (owner, 2026-12-02).

**Where the delegation threshold sits.** The checkpoints of section 3 are the frame. OZA and the website start at different settings; one checkpoint moves at a time; every use is logged; the reports are the evidence. The same evidence answers whether Vaquero should ever interject at a threshold ("are you sure?"), and where, without parenting or nagging.

The six questions this document once listed were answered by the owner as decisions on VAQ-341 on 2026-12-02 and are folded in above: the CLI may write to the member's clone; file and descendant changes are notices; Hold and Go is dropped; the tracker import reads the API from the CLI; claims are renewed by use; the CLI's report is trusted where the server has no clone.
