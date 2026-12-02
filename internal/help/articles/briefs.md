---
title: Briefs
section: using
summary: A project's brief: what it is, who it is for, its constraints and its first architectural choices, one Markdown document with every revision kept.
order: 13
---
A project's brief says what the project is, who it is for, the constraints it works within and its first architectural choices, each with a line of reasoning. It is free Markdown, written the way you would explain the project to someone joining it, not a form of fields. A project has at most one brief, and every revision of it is kept.

An agent reads it with `get_brief` over [MCP](/help/mcp) or `vaquero brief show KEY`, so a choice made once ("one binary, one SQLite file, because it installs anywhere") needn't be made again on every ticket.

## Writing the brief

Open the project and choose Brief, the first tab in the project's bar. With no brief yet, the page says what a brief is, over an empty box; write it in [Markdown](/help/markdown) and choose Save brief. Afterwards the page shows the brief rendered, with Edit brief to change it in place. Cancel, or Escape, closes the box; with changes, it asks first.

Agents write the brief with `save_brief` over [MCP](/help/mcp), `vaquero brief save KEY FILE` on the [command line](/help/cli), or `PUT /api/v1/projects/{key}/brief` through [the API](/help/api). Saving the same text changes nothing and adds no revision. The [intake](/help/agent-workflow#intake) prompt writes a project's first brief from what it reads, and leaves one you already have.

## Revisions

Each save that changes the text is a new revision, numbered from 1. The page lists them beside the brief, newest first, with who wrote each and when; choose one to read it on its own. Under a revision after the first, Show changes opens what changed from the revision before.

If someone saved since you opened the box, your save is refused: the brief as it is now is shown above the box, your text is kept in it, and saving again replaces it knowingly. The API answers such a save with `409` and the command line exits 3, each with the brief as it is now, as [plans](/help/agent-workflow#plans) do.

Activity lists each save as "wrote the brief for KEY" or "revised the brief for KEY (revision N)", under the Briefs, plans and decisions kind; the brief's text stays out of the history. Deleting a project deletes its brief; an export carries it, every revision included.

## The trail

The trail is one page per project, at `/p/{key}/trail`: everything decided about the project, oldest first, so it reads as a story. Open it from the brief's page (The trail, beside its heading) or the command palette. Each entry is one of these:

- **Decided**: a question or an approval you answered, directly or relayed by an agent; a ruling you made or overruled; or a decision an agent found already made, in a document, a ticket or a commit, shown as Found with where it was found.
- **Called**: a ruling an agent made as its own call, which you can overrule in [the inbox](/help/inbox).
- **Assumed**: a choice an agent made without anyone deciding it, open until you confirm or change it. Confirm keeps it; Change takes what it should be instead, in words. Either answers it, as you, and it then reads as decided.
- **Brief**: each revision of the brief, linking it.

The chips at the top show one kind alone. Each decision links to its page. Questions and approvals still waiting, and withdrawn ones, are not on the trail; open assumptions don't wait in the inbox or count in the sidebar, only here.

Agents ask an assumption with `ask_decision` and `basis` `assumed` (or `vaquero decision ask --assumed`), and record a found decision as a ruling with `basis` `found` and its `source` (`vaquero decision rule --found SOURCE`). They read the trail with `list_trail`, `vaquero trail KEY` or `GET /api/v1/projects/{key}/trail`.

## Where it stopped

When you come back to a project after a while, where it stopped says what was going on: what was in progress and its last work log entry, what was next, what is unanswered, what is still only assumed, and any branch not merged. Focus shows it at the top when nothing has happened in the project for three days:

    Stopped Nov 18, 2026, mid-task.
    In progress   VAQ-12 Import from CSV — “Parser done, dedupe not started.” (claude, Nov 18, 2026)
                  Next: “Dedupe the rows.” (claude, Nov 18, 2026)
    Next          VAQ-13 Export, then VAQ-9
    Unanswered    1 question: “Keep SQLite or move to Postgres?”
    Assumed       3 still unconfirmed
    Unmerged      run-a, branch vaq-12, 4 commits past main

It is read from what Vaquero has stored (tickets, work logs, decisions and runs), never from agent sessions, so it is right even when a session ended mid-task. Next is the first three tickets the ready queue would hand out. A branch's commits past main come from the project's repository when the server has it; otherwise the line shows the branch head Vaquero last recorded for the run, when its merge was asked, with the day. An agent reads the same with `where_stopped`, `vaquero stopped KEY` or `GET /api/v1/projects/{key}/stopped`.

## The next line

The next line is the one thing written for where it stopped: an agent says what it will do next on the ticket it works, and keeps the line current as it goes, beside its doing line. Unlike the doing line it lasts after the session ends, so intent is recorded before a stop, never asked for after one. It is a work log entry marked Next (`log_work` with `next` true, or `vaquero worklog next VAQ-12 "Dedupe the rows."`); the newest one is the ticket's next line, and exports carry it with the rest of the log.
