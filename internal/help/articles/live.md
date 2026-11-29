---
title: The live view
section: using
summary: What is happening now, across your projects or one, sized for a pane beside a terminal.
order: 11
---
Live shows what is going on this minute. Open it from Live in the sidebar, press `g v` (for the project you are looking at, else all projects), or go to `/live`; a project's own view is `/p/KEY/live`, the Live tab after Docs. It updates itself as things change, with no reload, and is laid out for a narrow window, such as a pane beside a terminal.

## What it shows

At the top, chips choose the scope: All projects, or one project by key. Then five counts:

- Ready: the todo tickets an agent can take now, by the same rule as Focus and the board.
- In flight: tickets in an in-progress or in-review status.
- Waiting on you: open questions and approvals, plus tickets in review, the same number as the Inbox badge. On a project's Live it is that project's share.
- Finished today and This week: tickets now in a done status that got there since midnight UTC, or since Monday 00:00 UTC. A ticket reopened since doesn't count.

Archived projects count nowhere.

In a narrow window the order is the counts, Waiting on you, Working now, then Stream, so what waits on you comes first. In a wide window Working now is on the left, the Stream in the middle and Waiting on you on the right.

## Waiting on you

Up to five items, open questions and approvals first, oldest first, each linking its decision; then tickets in review, each linking its page. "Inbox →" opens the rest. When nothing waits it says "Nothing waits on you."

## Working now

Each live agent session has a block (see [Now](/help/agents-and-claims#now)): its name, ticket, run, branch, how long it has been live, what it is doing or waiting on, and, at every width, its last action. Below the sessions are claims that no live session holds: "claimed outside a session", with who, the ticket, how long ago and when the lease ends ("until 14:30 UTC"), and "quiet for" in a warning colour when its ticket has had no change for 30 minutes. A claim that lapsed in the last hour on a ticket that is still open and unclaimed reads "claim on VAQ-12 lapsed 5m ago". With none of these it says "Nobody is working right now."

## Stream

The newest changes, 30 lines, newest first. An agent's run of changes on one ticket is one line, such as "claude · 6 log entries · 2 comments · moved to In review"; another person's or agent's change on the ticket, or 15 minutes of quiet, ends the run. Your own changes are one line each, and reorders are left out. "Full history" opens [the Activity page](/help/the-board#the-activity-page), for every project or the one you are in.

## Wall mode

Press `w` on Live, or add `?wall=1` to its address, to show it across a room: large type, the counts Ready, In flight, Waiting on you and Finished today, then Working now and the stream, with no sidebar, no top bar and nothing to click. The page never scrolls; what does not fit is left out, so the newest lines stay. From a wide window the stream sits beside Working now. It follows your light or dark setting and updates itself like Live. Press `w` or Escape to go back.
