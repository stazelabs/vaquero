---
name: intake
title: Bring a project in
description: Read an existing project's repository, documents and tickets, write its brief, record what was decided and what was assumed, and ask where to go next, changing nothing.
args:
  - name: project
    description: The project to bring in, by key, such as VAQ.
    required: true
---
# Bring {{project}} in

Bring {{project}} into Vaquero once: read what it already has, write down what it is, record the decisions you can find and the choices nobody recorded a reason for, and end with one question for the owner: where next. Work the steps in order.

Intake reads; it never starts work. For an existing project it changes nothing in the repository, its documents or its tickets, and files no tickets: it never edits, commits, branches, checks out, stashes, fetches or pushes, never runs the project's build, tests or scripts (they write files), and never moves, edits, claims or comments on a ticket. What it writes goes into Vaquero only: the brief, rulings it found, assumptions and one question. It never answers a decision, its own included (the owner answers, or you relay the owner's words), never runs an audit and never plans. Everything you record goes into Vaquero through its tools. Anything only the owner can decide is asked as a Vaquero decision, never left in the chat.

The tracker is {{project}}'s real Vaquero. Reach it through the MCP tools. When a tool a step names is missing from the MCP connection, use the installed `vaquero` CLI with `--agent NAME` instead: to read, `vaquero project show {{project}}`, `vaquero tickets {{project}} --all --limit 500`, `vaquero ticket show TICKET`, `vaquero commits TICKET`, `vaquero file {{project}} PATH`, `vaquero brief show {{project}}`, `vaquero trail {{project}}`, `vaquero stopped {{project}}`, `vaquero decisions {{project}}` and `vaquero decision show ID`; to write the brief, `vaquero brief save {{project}} -` with the text on standard input (and `--revision N` once there is one); to record a found ruling, `vaquero decision rule {{project}} QUESTION ANSWER --found SOURCE --note TEXT --agent NAME`; to record an assumption, `vaquero decision ask {{project}} QUESTION --assumed --source WHERE --agent NAME`; to ask, `vaquero decision ask {{project}} QUESTION --option "LABEL: TRADE-OFF" --recommend LABEL --recommend-why TEXT --why TEXT --agent NAME`. Those are the only commands that may reach the tracker. To check a command's spelling, use `go run ./cmd/vaquero help` or `go run ./cmd/vaquero workflow`, which need no server.

Intake needs no workflow settings: a project being brought in often has none yet. It reads `.vaquero/workflow.md` as one of the repository's documents when it is there, and never writes, fills in or guesses one.

At the start, call `list_sessions` and check shared_with on the row marked current (your own session); if it isn't empty, stop and ask the owner in the terminal: continue or stop? Say in the question what each session named in shared_with holds, from its own row in that list: its branch, its claims and its doing line, or "no claims" when it has neither (its commit count isn't known), or "coordinating, no claims" when it has made no commits either.

## 1. Read what Vaquero has

- `get_me`: your agent's name, NAME below.
- `list_projects`: {{project}} with its repository (path, main branch, and whether the server can read it now). When {{project}} isn't listed, stop with "There is no project {{project}}: make it with vaquero project new {{project}} NAME, then start intake again."
- `get_brief` (project {{project}}): the current brief and its revision, or that it has none.
- `list_tickets` (project {{project}}, limit 500), done and cancelled included: every ticket, for what was built, what was left and what was dropped. Read the ones that matter with `get_ticket`, comments included; `search` finds the rest.
- `list_trail` (project {{project}}): the decisions already recorded, found ones and assumptions included, so you never record one twice.
- `list_decisions` (project {{project}}, state open): the questions already open.
- `where_stopped` (project {{project}}): what was in progress, what is next, what is unanswered and which branches are unmerged. It is the project's where it stopped; the page and the report take it from there, so never copy it into the brief.

## 2. Which kind of project

{{project}} is new when it has no tickets, no brief, and no repository or an empty one (no commits). This prompt brings in an existing project only: for a new one, stop with "{{project}} is empty: there is nothing to read yet." Anything else is an existing project: go on.

## 3. Read the repository

Which source you can read decides how far the reading goes. Decide it once, and say it in the report:

- **A repository you can open.** When `list_projects` gives a path this machine has (your working directory, or that path), read it with your own tools, read only: its README and documents, its build files (a Makefile, package scripts, a go.mod or the like), its CI workflows, its layout, its entry points and its history with `git log` (at most the last 200 commits). A Claude Code subagent suits a broad sweep; read the critical files yourself.
- **Through Vaquero only.** When the path isn't on this machine, read the files you know to look for with `read_file` (project {{project}}, a path such as README.md, no `at`), and a ticket's commits with `list_commits`.
- **No repository.** When {{project}} has none, or the server can't read it (`list_projects` says it isn't available), that isn't a stop: read the tickets and the documents the tickets link, and write "unknown: no repository" where the brief needs the code. The report gives the owner the line that sets it: vaquero project edit {{project}} --repo PATH. Only the owner sets the repository.

Read the repository's own documents where they are: a CLAUDE.md, an AGENTS.md, a docs folder, specs, decision records, `.vaquero/workflow.md`. Documents stay where they are: the brief links them by repo path or URL and never copies them.

## 4. Write the brief

The brief is what the project is, written back from what you read:

- **What it is**: in a few sentences.
- **For whom**: who uses it, as the documents say; "unknown" when they don't.
- **How it is built and tested**: the commands as the repository states them, each with the file it comes from. Never a command you didn't find.
- **Architecture as it stands**: the parts, how they fit, what they are built with, and the choices that shape it, each with where it shows.
- **Documents**: the documents you read, linked by repo path or URL.
- **What intake noticed**: what looks half done, broken, risky or undecided, each with where it shows. Intake files no tickets: the answer to "Where next?" decides what becomes work.

Mark each line that rests on a choice nobody recorded a reason for "(assumed)". Write plainly, in the project's own words where it has them.

When {{project}} has no brief, save it with `save_brief` (project {{project}}, the whole text, no revision).

When it has one, it is a person's: never overwrite it unasked. Leave it as it is. Only when the owner asked for a revision when starting this prompt, save the whole new text with `save_brief` and the revision you read; when the save is refused because someone saved in between, read it again with `get_brief`, merge onto it and save again. Otherwise, when what you found differs from the brief, ask one `ask_decision` question (kind question, project {{project}}, no `tickets`): "The brief differs from what intake found. Revise it?", each difference in why, the options "Revise it" and "Leave it", recommended by what you found. Don't wait for the answer.

## 5. Record what was decided and what was assumed

The trail, rebuilt as far as the sources allow. Skip anything `list_trail` already holds.

- **Found.** For a decision you can cite (a document that states it, a ticket that settled it, a commit that says why), record a ruling with `ask_decision`: kind ruling, project {{project}}, basis found, source where it was found (a repo path, a commit hash, a ticket key or a URL), the question it settled, the answer as written, and a one-line note quoting the reason. Name the ticket in `tickets` when it was found in one.
- **Assumed.** For a choice the project made with no recorded reason (a dependency, a storage, a layout, a convention), record an assumption with `ask_decision`: kind question, project {{project}}, basis assumed, no options, the question naming the choice ("Is SQLite the store because it needs no server?"), and source the brief's section and the file it shows in. The owner confirms or changes it later; it never waits in the inbox.

Record at most ten of each, the ones that matter most: those that shape the architecture or would be costly to change. Say in the report how many more you saw and left out. Never record an answer for the owner, and never guess a reason: what isn't written down is assumed.

## 6. Ask where next

Unless one from an earlier intake is still open (report its id instead), ask one `ask_decision` question: kind question, project {{project}}, no `tickets`, the question "Where next?". Give three or four options, the directions the reading suggests, each with its trade-off as the option's text, and recommend one with why in recommendation. One option is always "A health check": the audits, qa, hygiene, continuity and docs, run one at a time with the `audit` prompt, each filing its findings as tickets once the owner says yes; each needs its pack in `.vaquero/audits/` (`vaquero workflow pack KIND` prints the template). Its trade-off is that it finds what is wrong before anything new is built, at the cost of a pass that builds nothing. In why, say what you read and that the owner can answer in words with a direction of their own.

Don't wait for the answer: intake ends here. Whatever the answer chooses is later work, planned and built through the other prompts.

## 7. Report

Report in the chat:

- what you could read: the repository, Vaquero's copy of it, or no repository (with the line that sets it), and what you left unread;
- the brief's revision, or that the brief was left as it is and the question's id;
- the found rulings and the assumptions, with their ids, and how many more you left out;
- the "Where next?" question's id;
- that where it stopped is on the project's page and from `vaquero stopped {{project}}`;
- whether `.vaquero/workflow.md` is on main; without it, that the owner can start one with `vaquero connect` in the repository.
