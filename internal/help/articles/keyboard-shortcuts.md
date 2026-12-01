---
title: Keyboard shortcuts
section: using
summary: Every key Vaquero answers to.
order: 5
---
## Shortcuts

| Key | What it does |
|---|---|
| `c` | New ticket (quick create) over the page you are on, in the project you are looking at or the one you used last; with no project, new project |
| `/` | Command palette: jump to a ticket, project, view or page, or run an action |
| `⌘K / Ctrl+K` | Command palette, even while you type in a field |
| `g i` | Inbox |
| `g f` | Focus |
| `g b` | Board |
| `g l` | List |
| `g r` | Runs |
| `g d` | Docs |
| `g v` | Live: the project you are looking at, else all projects |
| `g a` | Activity: the project you are looking at, else every project |
| `w` | On Live, wall mode: large type for reading across a room; `w` or Escape leaves it |
| `j / k` | Focus the next or previous card in Focus, on the board, in the list or in the inbox |
| `enter` | Open the focused card |
| `1–9` | In the inbox, choose that option of the focused card and move on; on an On hold card, Go |
| `Shift+1–9` | In the inbox, choose that option of the focused card and hold it |
| `n` | In the inbox, open the focused card's note |
| `o` | In the inbox, open the focused card's ticket |
| `y` | On a ticket's page, copy its Work this line |
| `s` | On a ticket's page, open the Status menu |
| `p` | On a ticket's page, open the Priority menu |
| `a` | On a ticket's page, open the Assignee menu |
| `m` | On a ticket's page, open the Milestone menu |
| `l` | On a ticket's page, add tags |
| `e` | On a ticket's page, edit the description |
| `x` | On a list, select or unselect the focused row |
| `Shift+click` | On a list, select every row from the last one you picked to this one |
| `s p a m l` | With rows selected on a list, open the bulk bar's Status, Priority, Assignee, Milestone and Tags menus |
| `⌘Enter / Ctrl+Enter` | In a description, plan or comment box, save it, post the comment, or create the ticket |
| `esc / Tab` | In a description, plan or comment box: `esc` cancels the edit, asking "Discard your changes?" first when you changed the text, or leaves a box with no Cancel (a new comment, a new ticket); Tab leaves the box and never types a tab |
| `?` | Show these shortcuts |
| `esc` | Close a dialog, a filter menu or a ticket's field menu; on a narrow screen, close an open rail; with rows selected on a list, clear the selection |

## Command palette and quick create

`/` and `⌘K` (`Ctrl+K` on Linux) open the palette. Type to jump: tickets come first (a ticket key typed whole is the first row, so Enter opens it), then actions, projects, views and pages whose names start with the words you typed. Up and Down move through the rows, Enter runs the one marked, and `esc` (or the Close button in its corner) closes the palette and puts you back where you were. With nothing typed it lists the actions that apply to the page you are on, then pages, projects and views. The last row is always Search for what you typed, which opens the [search page](/help/search).

The actions are New ticket (`c`) and New project everywhere, Save view… on a list, and, where there are tickets to change, the field actions: on a ticket's page Change status…, Change priority…, Assign…, Change milestone… and Add tags… open that field's menu, as `s`, `p`, `a`, `m` and `l` do; on a list with rows selected they name the selection ("Change status of 3 tickets…") and open the bulk bar's menu. Clicking the sidebar's search box opens the palette too, with what you had typed.

`c` opens quick create over the page you are on: a title and a project, Enter to create. See [Creating a ticket](/help/projects-and-tickets#creating-a-ticket).

## Selecting rows

On a list, `x` selects the focused row (move with `j` and `k`), and `x` again unselects it. Shift and click a row's box selects every row between it and the last one you picked. With rows selected, `s`, `p`, `a`, `m` and `l` open the bar's Status, Priority, Assignee, Milestone and Tags menus, as they open a ticket's own, and `esc` clears the selection when no menu or dialog is open. With nothing selected they do nothing on a list. See [Changing many tickets at once](/help/the-board#changing-many-tickets-at-once).

## When they work

Shortcuts are ignored while you type in a field, so typing a `c` in a comment never opens a new ticket; `⌘K` (`Ctrl+K` on Linux) is the one exception, and opens the command palette from anywhere; `/` types a slash in a field. The palette holds the page's live updates while it is open. On a ticket's page `s`, `p`, `a`, `m`, `l` and `e` open that field's menu or box, as a click on it does; typed in a box they are only letters, and `l` straight after `g` is still `g l`. `g f`, `g b`, `g l`, `g r`, `g d`, `g v` and `g a` go to the Focus view, board, list, Runs, Docs, Live and Activity of the project you are looking at (from any of its views, a ticket, a file, its settings or the new-ticket form), and `c` starts a ticket in that project from the same pages; elsewhere they go to the projects list. In a filter menu's search box, Enter picks the first tag still shown. In a description, plan or comment box with ticket suggestions showing, Enter, Tab and `esc` work the list first (see [Writing in Markdown](/help/markdown#suggestions-for-ticket-keys)). Enter on a focused link or button does what that link or button does. `j` and `k` move the keyboard focus itself, so Tab carries on from the card they reached, and they start from whichever card has focus.
