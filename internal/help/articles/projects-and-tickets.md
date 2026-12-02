---
title: Projects and tickets
section: using
summary: Keys, statuses, priorities, tags, sub-tickets, links and milestones, and how to rename, archive or delete a project.
order: 1
---
## Projects

A project has a name and a key. The key is 2 to 10 capital letters or digits, starting with a letter, such as `VAQ`. Its tickets are numbered from 1: `VAQ-1`, `VAQ-2`. Addresses accept any case and leading zeros (`/t/vaq-012` goes to `VAQ-12`).

## Project settings

A project's settings are eight pages under one side list, at `/p/{key}/settings` and `/p/{key}/settings/{section}`:

- **General** (`/settings`): name and description, the icon, and the key.
- **Workflow** (`/settings/workflow`): the agent workflow switch and the tier map.
- **Repository** (`/settings/repository`): the path, main branch, remote and fetching.
- **Statuses** (`/settings/statuses`), **Milestones** (`/settings/milestones`), **Tags** (`/settings/tags`) and **Links** (`/settings/links`), to other projects.
- **Archive or delete** (`/settings/archive`).

Each form returns to its own page, and a refusal shows there with its message. An old address with a `#anchor`, such as `/settings#repository`, opens the page that holds it. The Admin pages use the same side list. Anything that removes something for good, or breaks what points at it, asks first: deleting a status, tag, link or project, removing an icon image, changing the key, merging two tags.

## The projects page

The projects page shows each active project as a card, or as a row in a list: switch with Cards and List at the top, and the page remembers your choice. A row is two lines at any width: the icon, key, name and description, then the rest underneath; what doesn't fit is cut. Each shows the project's icon, name and key, the start of its description, and:

- **Counts**: tickets ready to start (by the same rule as the board's ready cards, and with the [agent workflow](/help/agent-workflow) on, its readiness too), in review, and open (everything not done or cancelled).
- **Milestone**: the open milestone due soonest (else the first open one), with how many of its tickets are done, or "No open milestone".
- **Last change**: when anything in the project last changed.
- **Links**: the projects it depends on, the projects that depend on it ("used by") and the ones it relates to, when it has any. See [Project links](#project-links).

The "⋯" button opens quick settings in place: the project's name and description, and its icon. Saving brings you back to the projects page. "All settings →" opens the project's [settings](#project-settings); the quick forms are the General page's own. Archived projects are listed under Archived at the end.

## Project icons

Every project shows an icon beside its name: on the projects page, in the sidebar, in the bar above the project's views, in the breadcrumb on its ticket pages and beside its tickets in search results. Until you choose one it is the project's monogram: the first letter or digit of each of the first two words of its name (or the first two characters of its key) on a colour of its own. The colour never changes, not even when the key does.

In project settings, General, under Icon, choose the monogram, a glyph, or an image of your own: a PNG, JPEG or WebP of up to 256 KB, shown square and cropped to fit. An uploaded image is kept when you switch back to the monogram or a glyph, so you can choose it again without uploading it. Remove image, under Icon, on the General page, deletes it (it asks first); if the project was showing it, it shows its monogram instead. `vaquero project icon` and [the API](/help/api) make the same changes.

The glyphs: folder, rocket, smartphone, globe, server, database, book, wrench, code, terminal, cloud, cpu, package, layers, palette, camera, music, gamepad, heart, star, sun, leaf, flame, zap, shield, bell, mail, map, compass, truck, plane, briefcase, graduation-cap, flask, bug, puzzle, lightbulb, hammer, chart and users.

## Statuses

Every new project starts with six statuses: Backlog, Todo, In progress, In review, Done and Cancelled. Each status belongs to a category of the same names, and the category decides where it shows on [the board](/help/the-board) and whether a ticket counts as open. In project settings you can rename statuses, add more (say, Testing in the in progress category), reorder them, or delete one no ticket uses. A new status goes after the last status of its category. Each category keeps at least one status. The [command line](/help/cli) (`vaquero statuses`, `vaquero status`) and [the API](/help/api) make the same changes.

## Tickets

A ticket has a title (up to 200 characters), a description in markdown, a status, a priority, an assignee, tags, an optional parent and an optional milestone.

- **Priority** is none, urgent, high, medium or low.
- **Tags** are words you make up as you go; a new one is created the first time you use it. See [Tags](#tags) to rename, merge or delete them.
- **Tier** is the execution tier, shown when the [agent workflow](/help/agent-workflow#execution-tiers) is on: design, light, standard or heavy, or none. A ticket may also name an exact **model**; otherwise the project's tier map picks one.
- **Sub-tickets** are tickets whose parent is another ticket in the same project. A ticket can't become its own ancestor.
- **Comments** are markdown. You can edit or delete your own.
- **Acceptance criteria** under a heading of that name in the description are tracked, each open, met or waived. See [Acceptance criteria](/help/criteria).

Every change is recorded in the ticket's history and on the Activity page, with one exception: reordering a card within its column shows only in the ticket's history. Renaming, merging or deleting a tag is one line on the Activity page and one in the history of each ticket it changed (a tag change from an older Vaquero that didn't record its tickets shows on the Activity page only).

## Creating a ticket

Press `c` on any page, or choose New ticket in a project's top bar, and a small window opens over the page. It asks for a title and a project: the project you are looking at, else the one you used last. Press Enter, or choose Create ticket, and the ticket is made. The window closes, you stay where you are, and a notice names the ticket ("Ticket VAQ-12 created.") with an Open link.

More fields adds the description, status, priority, assignee, milestone, tags and parent (and tier and model when the [agent workflow](/help/agent-workflow) is on). Changing the project there fetches that project's statuses and milestones and keeps what you typed in the description, priority, tags and parent. If a field is refused, the window stays open with the reason under it and nothing you typed is lost. Full form → opens the whole new-ticket page for the project, with the title filled in. With no project to create in, `c` goes to the new-project form instead.

## The ticket page

A ticket's page is one document, the full width of the window.

- **The head:** the project and key, the title, and a "…" menu beside it with Copy link (the ticket's address, without the part after `#`) and [Move to project](#moving-a-ticket-to-another-project). Under the title is the field bar: Status, Priority, Assignee, Parent, Milestone and Tags, each a small label above its value, then Tier with the model under it when the agent workflow is on. A field with nothing set reads "+ Milestone", dashed. With the workflow on, the head also says whether the ticket is ready. Work this gives the line to paste into a terminal.
- **The lifecycle strip:** under the field bar, one row from spec to release, each cell a small label above a short value that links to its detail. Done stages are green, the current one sits on a tinted ground and later ones are grey. **Spec** names the first spec, requirement or design file the ticket references, with "+1" for each other one (the agent workflow on only). **Plan** reads "rev 2 · approved", "rev 2 · not approved" or "rev 2 · approved, on hold" (with Go), or "No plan", with the readiness reason and its Ask or Ask again button under it; a sub-ticket covered by its epic's plan names the epic: "VAQ-12 rev 2 · approved". **Run** appears only for a ticket in a [run](/help/runs): its name linking the run page, then "run-w · 2 commits" (the branch's commits past main, loaded after the page with the git cells) while the run is unmerged, or "run-w · merged" once it is; a ticket in no run has no Run cell. **Commits** counts the commits that mention the ticket and the lines they changed, **Merged** says whether the newest is on main and on the remote ("main ✓ · origin ✓", "main ✓ · origin not yet", "main ✓ · unknown until fetched" before the first [fetch](/help/repositories#fetching)), and **Released** names the first tag that holds it, or "—". The git cells need the project's [repository](/help/repositories) and load after the page; with the workflow off they are all the strip has, and a project with no repository has no strip unless the ticket is in a run, when the strip shows its Run cell alone.
- **The document tabs:** Description (the text, then the sub-tickets with New sub-ticket, then the attachments), Plan (with its revision, "Plan · rev 2"), References (with the commits that mention the ticket) and Links. A tab counts what it holds; one with nothing has no count and says so, such as "No links yet."
- **Decisions** open on the ticket show between the document and the conversation, with the workflow on.
- **The conversation tabs:** Comments (the default, with the comment box at the bottom), Work log (an agent's progress, the newest 50 entries, newest first; see [the work log](/help/agents-and-claims#the-work-log)) and History, each with its count. Above the comments, the newest work log entry is one line, its author, age and first line, linking the Work log tab.

The tabs' counts, the Work log and its newest-entry line, and the References and Links lists follow changes made elsewhere, such as an agent logging its work, without a reload; the comments and the history show new entries when the page is opened again.

A tab is in the page's address: `/t/VAQ-12#plan` opens the Plan tab, and choosing a tab writes its name there, so a copied address opens the same tab. The left and right arrow keys move between the tabs of a row, and Home and End go to its first and last. Without JavaScript every tab's content shows, one after another.

## Editing a ticket

Every field is changed in place on the ticket's page; there is no edit form.

- **Status, Priority, Assignee, Milestone** and, with the workflow on, **Tier**: click the chip to open its menu and choose. The choice saves at once. The tier's menu also holds the model. When Status, Assignee or Milestone is set, its menu ends with a link to the list filtered to that value ("All in Todo →", "All assigned to Ada →", "All in Beta →"); Tab reaches it and Enter follows it. Priority and Tier have none.
- **Tags:** each tag's name links to the list filtered by it ("All tagged ui"); the × beside it removes the tag.
- **Parent:** click the chip and type a key, or a number for a ticket of the same project; Vaquero suggests this project's tickets as you type. Enter saves, Escape closes the box and puts back what it held. Remove parent clears it.
- **Tags:** type one or more names, separated by commas, and press Enter to add them; a name the project already has keeps its spelling, so `UI` adds `ui`. The × on a tag removes it.
- **Title:** click it, or press Enter on it, to change it. Enter saves, Escape puts it back.
- **Description:** click the text, or Edit, in the Description tab, to open it with Save description and Cancel; the cursor goes where you clicked. A ticket with no description shows Add a description instead. Paste or drop files into it to attach them. A click on a link, an image or a task box does what it always did, and selecting text to copy it opens nothing.
- **Comments:** click the text of your own comment, or Edit under it, to change it in place. Other people's and agents' comments open nothing.

In an open box, `⌘Enter` (`Ctrl+Enter` on Linux) saves, and Escape or Cancel closes it; when you changed the text, Vaquero first asks "Discard your changes?", and Cancel there keeps your text.

From the keyboard, `s`, `p`, `a`, `m` and `l` open the Status, Priority, Assignee, Milestone and Tags menus, and `e` opens the description (see [Keyboard shortcuts](/help/keyboard-shortcuts)). Each save carries the version the page read, so a change someone else made meanwhile is never overwritten: see [Editing and conflicts](/help/editing-and-conflicts). When someone else has claimed the ticket, the Assignee chip says until when, and a save still goes through with a note saying who holds it.

## Tags

Tags match whatever their case: `UI`, `ui` and `Ui` are one tag, which keeps the spelling it was first given. Project settings list each tag the project's tickets carry, with how many carry it.

- **Rename** a tag to change it on every ticket in the project. Other projects that use the same tag keep it as it was, unless only its case changes, which respells it everywhere.
- **Merge** by renaming a tag to a name the project already has. Vaquero asks first, then tags those tickets with the other tag; a ticket that had both keeps one.
- **Delete** a tag to take it off every ticket in the project, after a confirmation. Its tickets stay as they are otherwise.

The same changes can be made with `vaquero tag` or [the API](/help/api#writing). Each of these is one line on the Activity page and one in each changed ticket's history, and it raises the version of every ticket it changes, so a ticket page opened before it asks you to look again rather than putting the old tag back.

## History

A ticket's History tab lists its history, newest first. When the description changes, "Show changes" under that line opens the edit as a line diff: removed lines marked `-`, added lines `+`, with long unchanged stretches folded. Descriptions longer than 64 KB on either side are noted as too long to show, and edits made before Vaquero 0.1.5 show the line only. The Activity page shows the line without the diff.

Dragging a card up or down its column is recorded too. Several drags in a row by the same person, with nothing else between them, read as one line, such as "reordered VAQ-4 in Todo 3 times". In the same way, several work log entries in a row by one agent on one ticket read as one line, here and on the Activity page: "logged 5 entries on VAQ-4".

A line about a link names the other ticket as it is now: its current key, linked, even after its project's key changed, or "a deleted ticket" once it is gone. Links recorded before Vaquero 0.1.3 whose other ticket could not be identified keep the key they were made with.

## Links

A ticket can block, relate to or duplicate another ticket, in any project. Vaquero refuses a link that would make a loop of blockers, directly or through a chain (`VAQ-1` blocks `VAQ-2` blocks `VAQ-3` blocks `VAQ-1`), and refuses two tickets duplicating each other. An open blocker keeps a ticket from being ready on the board.

On a ticket with no links yet, the form sits behind an "Add link" button. In the ticket box, type a number for a ticket of the same project (`12` or `#12`), a full key for another project's (`OTH-3`), or words of a title; Vaquero suggests up to ten matching tickets as you type.

## Project links

A project can depend on another project, or relate to one. A mobile app that uses a web app's API depends on the web app; the web app is then "used by" the mobile app. Add and remove links in project settings, under Links, or with `vaquero project link` and `vaquero project unlink` (see [The command line](/help/cli)). They show on the projects page and in the project's API answer.

Links only describe how projects fit together: they don't hold up any work. To say that one piece of work waits on another, link the two tickets with "blocks", in any project. Vaquero refuses a project linking to itself, the same link twice (two projects relate either way round), and a loop of "depends on", directly or through a chain. Deleting a project removes its links.

## Milestones

A milestone is a named goal with a description and an optional due date. The board's Milestone menu shows each open milestone's progress, and choosing one shows only its tickets. Close a milestone when it ships. Milestones are added and changed in project settings, or with `vaquero milestone` and [the API](/help/api).

## Moving a ticket to another project

On a ticket's page, open the "…" menu beside the title, choose a project under "Move to project", then Move ticket and Confirm. From the command line it is `vaquero ticket transfer VAQ-12 OTH`; the API has `POST /api/v1/tickets/{ticket}/move-to`, and a [bulk change](/help/api#bulk-changes) can move tickets too.

- The ticket takes the next number in its new project (`OTH-31`). Its old key keeps leading to it: `/t/VAQ-12` goes to `/t/OTH-31`, and the API, the command line and agents accept `VAQ-12` and answer for `OTH-31`. A ticket that moves again, or back, keeps every old key.
- Its sub-tickets move with it, each taking a new number too. A sub-ticket can't move on its own: move its parent, or detach it first.
- Its status, milestone and assignee carry over by name. A status the new project doesn't have becomes that project's first status of the same kind (a todo stays a todo); a milestone it doesn't have is dropped.
- Its comments, attachments, links, plan and history stay with it. The move is one line in its history and on the Activity page, naming both projects.
- With the [agent workflow](/help/agent-workflow) on, a moved ticket needs approving again in its new project, and again if it comes back: an approval counts only when it was asked after the ticket last arrived where it is. That holds for its sub-tickets too, even after one is detached from it. Its earlier approvals stay in its history but no longer make it ready. Only you, not an agent, can move a ticket out of a project with the workflow on into one with it off. Open decisions about it stay in the old project; the move's line counts them, and a plan approval asked there can no longer approve it.

## Changing a project key

In project settings, General, under Key. Vaquero asks first. The old key stops working at once: links, branch names and commit messages that use it no longer lead anywhere, and another project may take it.

## Archiving and deleting

Archiving hides a project at the bottom of the list and stops new tickets; restore it any time. Vaquero asks before it archives a project, deletes a status or deletes a comment; Cancel or Escape leaves everything as it was. Deleting removes the project, its tickets, comments, links and history for good; a ticket that moved to another project earlier stays there, with its history, and its old key here stops working. You type the project's key to confirm, and Vaquero takes a snapshot of the database first (see [Your data and backups](/help/data-and-backups#backups)).
