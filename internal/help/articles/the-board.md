---
title: The board
section: using
summary: Focus, the board's columns and rails, the ready mark, filter menus and milestones, dragging, live updates and the list.
order: 2
---
## Focus

A project opens on Focus, which answers what's next and what just finished. It has three lanes, side by side on a wide screen and stacked on a phone:

- **Next** shows the ready tickets (see [Ready tickets](#ready-tickets)), most urgent first (Urgent, High, Medium, Low, then no priority), and in board order within a priority. It shows five; "N more ready" opens the rest in place. "M waiting" lists the todo tickets that aren't ready, each with why: "Blocked by" the open ticket blocking it, "Its epic is blocked by" the open ticket blocking its nearest blocked parent or grandparent, "Has open sub-tickets", "Claimed by" or "Assigned to" someone, and with the [agent workflow](/help/agent-workflow#readiness) on, its readiness reasons, such as "Ask for plan approval." With Mine on, Next shows the todo tickets assigned to you first, then the ready ones. When nothing is ready the lane says "Nothing ready. Triage the backlog.", and names Needs decision when the project has that status.
- **In flight** shows the in progress tickets, then the in review ones, eight to a status before "N more". Each card shows its claim, as on the board.
- **Just finished** shows the tickets done in the last seven days, newest first, each with its day: "today", "yesterday", then the weekday. It shows eight before "N more this week"; "Older: in List" opens the list on done tickets.

When nothing has happened in the project for three days, Focus opens with [where it stopped](/help/briefs#where-it-stopped) above the lanes.

Focus takes the same filters as the board, and a board address bookmarked before Focus existed (`/p/KEY?tag=ui`) opens Focus with its filters. The board itself is at `/p/KEY/board`. The tabs under the project name, Focus, Board and List, keep the filters as you switch. Focus updates itself like the board, and the lanes you opened stay open.

## Runs on cards

A ticket in an unmerged [run](/help/runs) shows the run's name with its glyph on its board card and in the list. On Focus, the In flight lane groups a run's in-flight tickets under one header, "run-w · claude · 3 tickets", ahead of the status groups; the header links the run page. A merged run's tickets are marked no more, and a ticket in no run looks as before.

## Columns and rails

The board shows a project's tickets by status. Todo, in progress and in review statuses are full columns. Backlog and cancelled statuses are narrow rails at the edges: click one to open it. On a narrow screen an open rail lies over the columns instead of pushing them aside; close it with its close button, by clicking the rail again, or with esc. Each column's header counts its tickets; a done column's counts "N this week", since done columns show the last seven days. A column, or an open rail, shows at most 20 tickets: a longer one ends with "20 of 34 · See all in the list". A done column with older tickets ends with "See older in the list" (or the one link, when both apply). Either link opens [the list view](#the-list-view) with the board's filters at that status's section, unfolded. A done column shows the newest 20 of its week. A card dropped at the foot of a long column takes the last place shown; the card that was there moves past the cut, into the list.

## Ready tickets

A card marked **Ready**, with an accent edge, is a ticket someone could start now: it is in a todo status, nobody is assigned, no open ticket blocks it or any open ticket above it (its parent, that ticket's parent, and so on, up to 16 levels), and it has no open sub-tickets. A sub-ticket that blocks its own epic, to be done first, holds back only the epic. This holds whether or not the agent workflow is on. With the [agent workflow](/help/agent-workflow#readiness) on, it also needs a current plan approval, and each card shows its tier.

## Filters

The filter row under the project name narrows Focus, the board and the list. Mine (assigned to you) and Agents (assigned to agents) are chips. Priority, Milestone and Tags are menus: open one and pick a choice, or pick it again to clear it. The Tags menu lists every tag in the project and has a search box that narrows the list as you type. Each filter in force shows as a chip with a ×, which removes it. The Milestone menu lists each open milestone with its due date, how far along it is ("3 of 8 done") and a bar, then "No milestone · 5 open" (on Focus and the list, plain "No milestone"); pick one to show only its tickets, and the menu's button names it, "Milestone: Beta". The board then opens with one line above its columns naming the milestone, its due date and progress, with a × that clears the milestone filter alone; filtered to "No milestone", the line counts the open tickets without one. Filters live in the address, so you can bookmark or share a filtered board. Clear filters puts everything back. A saved address whose tag no ticket in the project carries any more (the tag was renamed, merged or deleted) says "No tag bug in this project." instead of showing an empty board, with a link that clears just the tag filter.

## Moving cards

Drag a card to another column to change its status, or within a column to reorder it. If the move is refused (the ticket changed, or the status was deleted), the board reloads and says why. If it doesn't go through at all (an error, or Vaquero isn't running), the card goes back where it was and a message says so.

## Live updates

Focus, the board, the list view, [Live](/help/live) and the Activity page's first page update themselves when anything changes (a later page shows "N new events · Show" instead, so its rows never move under you), whether from another tab, the command line or an agent. A refresh waits while you are dragging. Updates pause while the tab is hidden and catch up when you come back. A page also catches up on changes made while it was loading, or while Vaquero was restarting.

## The list view

List shows every status, done and cancelled included, with every ticket that matches the filters. Use it to find older work. Each status is a section you can fold by clicking its name; this browser remembers which are open, for each project. A board column's link (`#status-ID` in the address) unfolds its section and scrolls to it, without changing what this browser remembers. Done and cancelled statuses start folded, and show 50 tickets at a time: "Show 50 more" adds the next 50, and the list keeps showing them when it updates itself. Besides the board's filters it has a Status menu (Backlog, Todo, In progress, In review, Done, Cancelled), which shows only the statuses in that category, unfolded; `?category=done` in the address does the same, and `?status=ID` (a status's id, which the ticket page's "All in Todo →" link uses) shows that one status unfolded, with a "Status: Todo" chip that clears it; an id that isn't the project's shows nothing, and a category it doesn't know shows every status. The board and Focus have no category or status filter, since their columns already are the categories, and ignore them in the address.

## Grouping and sorting the list

The list's filter row ends with a Group menu and a Sort menu, each showing its choice: "Group: Status" and "Sort: Board order" until you change them. Group by Status (the default), Priority, Assignee or Milestone. Priority groups run Urgent to Low, then "No priority"; assignee groups are ordered by name, with "Unassigned" last; milestone groups are ordered by due date (milestones with no date after those with one), then name, with "No milestone" last. Grouping by anything but status puts the finished tickets into two folded groups at the end, "Done" and "Cancelled", which show 50 at a time as before, so the group you grouped by isn't buried under them. Sort orders the tickets inside each group: Board order (the default), Priority (Urgent first, none last), Status (by category, then the status's place in the project), Assignee (by name, unassigned last) or Milestone (by due date, then name, none last). Tickets that tie keep board order. The choices are `by=priority|assignee|milestone` and `sort=priority|status|assignee|milestone` in the address, so a grouped list can be bookmarked; this browser remembers which groups are open, for each list (a project's, a view's, Tickets). Focus and the board have neither menu and ignore both in the address.

## Lists across projects

The Projects menu in a list's filter row shows what the list covers: "Projects: VAQ" on a project's list, "Projects: All" on `/list`, which lists the tickets of every project that isn't archived under the page name "Tickets". Choose "All projects" to see them all, or pick projects to add them to the list or take them out of it; the choice lives in the address as `project=ID`, repeated, so a list can be bookmarked (an archived project is included when its id is named). A list across projects works like any other: it takes the tag, priority, assignee and category filters, Group and Sort, and each row shows its full key, such as OTH-4. Because statuses and milestones belong to one project, the Status filter and the Milestone menu are left out there, except "No milestone"; grouping by status groups by category ("In progress"), and grouping by milestone labels each group with its project, "VAQ · Seat". Sorting by Status orders by category, then by project and board order. Take the list down to one project and it returns to that project's own list, with its Milestone menu.

## Saved views

A list you come back to can be saved under a name. Save view, at the end of every list's filter row, asks for a name and keeps the list as it is: its filters, its projects, and its Group and Sort. A view saved from a project's list keeps that project; one saved from "Tickets" keeps the projects chosen there, or every project when none is. Names are yours alone: one name per view, whatever its case, at most 80 characters on one line.

Saved views are listed in the sidebar under Views, by name, and each opens at `/views/ID`, which shows the list as saved, one project or several. Change a filter there and the address shows the change, with "Showing changes to this view.": Save changes keeps the new filters, and Reset goes back to the saved ones. The menu beside the view's name renames it or deletes it; Delete view asks first, and the view's tickets stay as they are. A view whose projects have all been deleted says "This view's projects are gone." rather than showing every project. Views live in the web only; agents filter through [the API's](/help/api) own parameters. In Activity, saving, changing and deleting a view are listed under Access.

## Changing many tickets at once

Every row of the list has a box. Tick some, and a bar appears under the list with "3 selected" and the menus Status, Priority, Assignee, Milestone and Tags. Choosing an item changes every selected ticket at once, as if you had changed each one yourself: each gets its own entry in its history. Shift and click a second box to select every row between it and the last one you picked, or use `x` on the focused row. Tags offers an "Add tag" box with its Add button, and "Remove" for each tag the list has. "Clear selection" (or `esc`) empties the selection.

A list across projects offers the statuses and open milestones of all its projects by name, and a ticket whose project has no status of that name fails on its own while the others change. A ticket someone else changed since the list was drawn also fails alone, with the same message a single save gives, and stays selected so you can look at it; the others are cleared. The toast says "Changed 3 tickets." or, when some failed, "Changed 2 of 3 tickets. VAQ-2: …". A ticket another person or agent has claimed is changed, and the toast says who holds the claim. Select at most 100 tickets at a time. The list updates itself as before, and the selection stays while it does. Agents do the same through [the API's bulk route](/help/api#bulk-changes).

## Keys

`c` makes a ticket, `g f`, `g b` and `g l` switch between Focus, board and list, and `j` and `k` move between cards. See [Keyboard shortcuts](/help/keyboard-shortcuts).

## The Activity page

Live's Full history link opens `/activity` (and `/p/KEY/activity` for one project), which lists every change, newest first, 100 to a page. Each row has when it happened (UTC, with the age on hover), who, the ticket and what happened; open a row to see each changed field as "from → to", where the change came from ("via cli", with the client, harness, model, run and session when reported), its sequence number and its time to the second. A description edit says so and links the ticket's History tab; the text is never shown here. Several work log entries in a row by one agent on one ticket are one row, with each entry listed inside.

Filters live in the address, so a view can be bookmarked or shared: Project, Who (people, agents or one agent), Kind (Tickets, Comments, Work log, Attachments, Links and references, Claims, Briefs, plans and decisions, Runs and audits, Sessions, Project settings, Access, Reorders; pick several), a ticket's key (its whole history, including what it did under an old key, from every project), and from and to days. Reorders are listed only when you pick that kind. "Older →" and "← Newer" page through history without skipping or repeating a row while events arrive; "Oldest first" in the Order menu reverses the page. A value that matches nothing, such as a project that doesn't exist, says so with a link that clears only that filter. [The API](/help/api), `vaquero activity` and `recent_activity` take the same filters.
