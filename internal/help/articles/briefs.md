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

Agents write the brief with `save_brief` over [MCP](/help/mcp), `vaquero brief save KEY FILE` on the [command line](/help/cli), or `PUT /api/v1/projects/{key}/brief` through [the API](/help/api). Saving the same text changes nothing and adds no revision.

## Revisions

Each save that changes the text is a new revision, numbered from 1. The page lists them beside the brief, newest first, with who wrote each and when; choose one to read it on its own. Under a revision after the first, Show changes opens what changed from the revision before.

If someone saved since you opened the box, your save is refused: the brief as it is now is shown above the box, your text is kept in it, and saving again replaces it knowingly. The API answers such a save with `409` and the command line exits 3, each with the brief as it is now, as [plans](/help/agent-workflow#plans) do.

Activity lists each save as "wrote the brief for KEY" or "revised the brief for KEY (revision N)", under the Briefs, plans and decisions kind; the brief's text stays out of the history. Deleting a project deletes its brief; an export carries it, every revision included.
